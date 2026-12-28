#!/usr/bin/env bash
# releases.json 只记录管理员批准的版本。普通合并可以连续改同一个待发版本。
set -euo pipefail

fail() { echo "$*" >&2; exit 1; }
versions() {
    jq -sS 'map({key:.id,value:.version}) | from_entries' plugins/*/plugin.json
}
if [[ ${1:-} == --versions ]]; then versions; exit; fi

case $GITHUB_EVENT_NAME in
    pull_request) base=$(jq -er '.pull_request.base.sha' "$GITHUB_EVENT_PATH") ;;
    push) base=$(jq -er '.before' "$GITHUB_EVENT_PATH") ;;
    workflow_dispatch) base=HEAD ;;
    *) fail '未知的运行来源' ;;
esac
git rev-parse --verify "$base^{commit}" >/dev/null
[[ -f releases.json && ! -L releases.json ]] || fail '不能删除或替换发布清单'
current=$(versions)
plan=none
if ! git cat-file -e "$base:releases.json" 2>/dev/null; then
    # 初次启用时只导入已发布的版本，不允许借此发包。
    cmp -s releases.json <(printf '%s\n' "$current") || fail '首次导入必须与插件清单一致'
    previous=$current
else
    previous=$(git show "$base:releases.json")
fi
# 上批尚未发布完成时不可重新占用它的版本号。缺失标签必须恢复原运行。
for tag in $(jq -r 'to_entries[] | "\(.key)/v\(.value)"' <<< "$previous"); do
    git show-ref --verify --quiet "refs/tags/$tag" || fail "$tag 尚未发布完成，请先恢复上一批发布"
done
jq -e --argjson old "$previous" '($old | keys) - keys | length == 0' <<< "$current" >/dev/null || fail '不能移除已发布的插件'
if ! git diff --quiet "$base" HEAD -- releases.json && git cat-file -e "$base:releases.json" 2>/dev/null; then
    [[ $current != "$previous" && $(git diff --name-only "$base" HEAD) == releases.json ]] || fail '发布 PR 只能更新发布清单'
    cmp -s releases.json <(printf '%s\n' "$current") || fail '发布清单必须包含本批全部版本'
    if [[ $GITHUB_EVENT_NAME == pull_request ]]; then
        pulls=$(jq -c '[.pull_request]' "$GITHUB_EVENT_PATH")
    else
        pulls=$(gh api "repos/$GITHUB_REPOSITORY/commits/$GITHUB_SHA/pulls" | jq -c --arg sha "$GITHUB_SHA" '[.[] | select(.merged_at != null and .merge_commit_sha == $sha)]')
    fi
    head=$(jq -er --arg repo "$GITHUB_REPOSITORY" '[.[] | select(.user.login == "github-actions[bot]" and .base.ref == "main" and .head.repo.full_name == $repo and .head.ref == "release/plugins")]
        | select(length == 1) | .[0].head.sha | select(test("^[0-9a-f]{40}$"))' <<< "$pulls") || fail '必须由同仓机器人通过 release/plugins 发起发布'
    [[ $(git show -s --format=%P "$head") == "$base" ]] || fail '发布 PR 已过期，请等待重新汇总'
    [[ $(git show -s --format=%P HEAD) == "$base $head" && $(git rev-parse 'HEAD^{tree}') == "$(git rev-parse "$head^{tree}")" ]] || fail '合并结果与发布 PR 不一致'
    plan=release
elif [[ ${GITHUB_HEAD_REF:-} == release/plugins ]]; then
    fail '发布分支必须汇总待发布版本'
elif [[ $current != "$previous" ]]; then
    plan=pending
elif [[ $GITHUB_EVENT_NAME == workflow_dispatch ]]; then
    plan=refresh
fi
printf 'plan=%s\nsnapshot=%s\n' "$plan" "$(git rev-parse HEAD:releases.json)"
