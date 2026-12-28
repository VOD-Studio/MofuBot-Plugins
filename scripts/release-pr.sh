#!/usr/bin/env bash
set -euo pipefail
branch=release/plugins
bot='github-actions[bot]'
email="41898282+$bot@users.noreply.github.com"
repo=VOD-Studio/MofuBot-Plugins
api=repos/$repo
[[ $GITHUB_REPOSITORY == "$repo" && $GITHUB_REF == refs/heads/main && $GITHUB_REF_PROTECTED == true ]]
[[ $GITHUB_SHA == "$(git rev-parse HEAD)" ]]
# 并发构建可能乱序完成；旧任务不能覆盖新主线的汇总。
if [[ $(gh api "$api/git/ref/heads/main" --jq .object.sha) != "$GITHUB_SHA" ]]; then
    echo '主线已更新，由新提交汇总。' >> "$GITHUB_STEP_SUMMARY"
    exit 0
fi
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
bash scripts/release-plan.sh --versions > "$work/next.json"
jq -es --slurpfile old releases.json '
    map(select(.version != $old[0][.id]) | {id, version, min_mofubot, previous: $old[0][.id]})
    | sort_by(.previous != null, .id) | select(length > 0)
' plugins/*/plugin.json > "$work/changes.json"
title=$(jq -r '
    (map(select(.previous == null)) | length) as $new
    | [if $new > 0 then "新增 \($new) 项" else empty end,
       if length > $new then "更新 \(length - $new) 项" else empty end]
    | "chore(release): 官方插件版本发布（\(join("，"))）"
' "$work/changes.json")
{
    echo '## 版本变更'
    echo
    echo '| 插件 | 当前版本 | 发布版本 | 最低 MofuBot 版本 |'
    echo '| --- | --- | --- | --- |'
    jq -r '.[] | "| `\(.id)` | \(.previous // "首次发布") | \(.version) | \(.min_mofubot // "未指定") |"' "$work/changes.json"
    echo
    echo '## 发布条件'
    echo
    echo '- 核对发布版本及最低 MofuBot 版本要求。'
    echo '- 最新提交须通过 **CI OK**。如需授权运行检查，请选择 **Approve and run workflows**。'
    echo
    echo '合并此 PR 将触发插件发布及市场目录更新。合并前，工作流会根据主分支自动更新发布清单。'
    echo
    echo "基线提交：$GITHUB_SHA"
} > "$work/body"
pulls=$(gh api -X GET "$api/pulls" -f state=open -f base=main -f "head=VOD-Studio:$branch")
number=$(jq -er --arg bot "$bot" --arg repo "$repo" '
    if length == 0 then ""
    elif length == 1 and .[0].user.login == $bot and .[0].head.repo.full_name == $repo then .[0].number
    else error("发布分支已有非机器人的 PR") end' <<< "$pulls")
old=$(git rev-parse --verify --quiet "refs/remotes/origin/$branch" || true)
if [[ -n $old ]]; then
    if [[ $(git show -s --format=%ae "$old") != "$email" || $(git show -s --format=%ce "$old") != "$email" ||
        $(git diff --name-only "$old^" "$old") != releases.json || $(git rev-list --count "$GITHUB_SHA..$old") -gt 1 ]]; then
        echo '发布分支含非机器人提交，拒绝覆盖。' >&2
        exit 1
    fi
fi
# 只从已检查的树替换清单，不能把工作目录里其他文件带入发布 PR。
export GIT_INDEX_FILE=$work/index
git read-tree "$GITHUB_SHA"
git update-index --cacheinfo "100644,$(git hash-object -w "$work/next.json"),releases.json"
tree=$(git write-tree)
if [[ -z $old || $(git show -s --format='%P %T' "$old") != "$GITHUB_SHA $tree" ]]; then
    head=$(git -c user.name="$bot" -c user.email="$email" commit-tree "$tree" -p "$GITHUB_SHA" -m "$title")
    git -c 'credential.helper=!gh auth git-credential' push --force-with-lease="refs/heads/$branch:$old" origin "$head:refs/heads/$branch"
fi
if [[ -z $number ]]; then
    url=$(gh api -X POST "$api/pulls" -f base=main -f head="$branch" -f title="$title" -F "body=@$work/body" --jq .html_url)
else
    url=$(gh api -X PATCH "$api/pulls/$number" -f title="$title" -F "body=@$work/body" --jq .html_url)
fi
printf '待发布：[查看发布 PR](%s)\n' "$url" >> "$GITHUB_STEP_SUMMARY"
