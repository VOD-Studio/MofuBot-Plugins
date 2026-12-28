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
jq -r --slurpfile old releases.json 'to_entries[] | select(.value != $old[0][.key]) | "- `\(.key)`：\($old[0][.key] // "首次发布") → **\(.value)**"' "$work/next.json" > "$work/list"
[[ -s $work/list ]]
title='chore(release): 发布待更新的官方插件'
{
    echo '合并后才会发布以下插件。后续合入的变更会自动汇总到此 PR，请勿直接修改发布分支。'
    echo
    cat "$work/list"
    echo
    echo '确认本批版本和最低宿主要求。若检查等待批准，请点击 **Approve and run workflows**，等最新提交的 **CI OK** 通过后再合并。'
    echo
    echo "基线：$GITHUB_SHA"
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
