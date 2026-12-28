#!/usr/bin/env bash
# 用临时 Git 对象构造 PR 合并结果；不接触实际分支、远端或发布接口。
set -euo pipefail
plan=$PWD/scripts/release-plan.sh
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
git init -q
git config user.name tester
git config user.email test@example.org
export GITHUB_EVENT_PATH=$work/event GITHUB_REPOSITORY=owner/plugins GITHUB_HEAD_REF=feature
mkdir -p plugins/demo
manifest() { printf '{"id":"demo","version":"%s"}\n' "$1" > plugins/demo/plugin.json; }
commit_tree() {
    git update-index --add -- plugins/demo/plugin.json releases.json
    git commit-tree "$(git write-tree)" -m test "$@"
}
expect() {
    local result
    result=$(GITHUB_EVENT_NAME=$1 bash "$plan")
    [[ ${result%%$'\n'*} == "plan=$2" ]] || { echo "期望 $2，实际 $result" >&2; exit 1; }
}
expect_rejected() {
    if GITHUB_EVENT_NAME=${2:-pull_request} bash "$plan" > /dev/null 2>&1; then
        echo "不应允许：$1" >&2
        exit 1
    fi
}
event() {
    jq -n --arg base "$1" --arg head "$2" --arg author "$3" --arg repo "$4" \
        '{before:$base, pull_request:{base:{sha:$base,ref:"main"},head:{sha:$head,ref:"release/plugins",repo:{full_name:$repo}},user:{login:$author}}}' > "$GITHUB_EVENT_PATH"
}
manifest 1.0.0
bash "$plan" --versions > releases.json
initial=$(commit_tree)
git update-ref HEAD "$initial"
git tag demo/v1.0.0
expect workflow_dispatch refresh
manifest 1.1.0
base=$(commit_tree -p "$initial")
git update-ref HEAD "$base"
event "$initial" "$base" tester "$GITHUB_REPOSITORY"
expect push pending
expect pull_request pending
expect workflow_dispatch pending
export GITHUB_HEAD_REF=release/plugins
expect_rejected '不含清单的发布分支'
bash "$plan" --versions > releases.json
head=$(commit_tree -p "$base")
git update-ref HEAD "$(commit_tree -p "$base" -p "$head")"
bot='github-actions[bot]'
event "$base" "$head" "$bot" "$GITHUB_REPOSITORY"
expect pull_request release

# 主线压缩提交与 PR 的原始提交不同；源分支已删除时只能从 GitHub 读取原树。
export GITHUB_SHA
GITHUB_SHA=$(git commit-tree "$(git rev-parse "$head^{tree}")" -m squash -p "$base")
git update-ref HEAD "$GITHUB_SHA"
expect_rejected 'PR 检查不能接受单亲提交'
gh() {
    case "$*" in
        *"/pulls "*) cat "$GITHUB_EVENT_PATH.pulls" ;;
        *"/git/commits/$PR_HEAD") cat "$GITHUB_EVENT_PATH.commit" ;;
        *) return 1 ;;
    esac
}
export -f gh
export PR_HEAD=$head
merged_pr() {
    jq --arg sha "$1" '[.pull_request + {merged_at:"2026-01-01",merge_commit_sha:$sha}]' "$GITHUB_EVENT_PATH" > "$GITHUB_EVENT_PATH.pulls"
}
snapshot() {
    jq -n --arg sha "$head" --arg base "$1" --arg tree "$2" \
        '{sha:$sha,parents:[{sha:$base}],tree:{sha:$tree}}' > "$GITHUB_EVENT_PATH.commit"
}
tree=$(git rev-parse "$head^{tree}")
snapshot "$base" "$tree"
merged_pr "$GITHUB_SHA"
expect push release
snapshot "$initial" "$tree"
expect_rejected '压缩合并使用过期基线' push
snapshot "$base" "$(git rev-parse "$base^{tree}")"
expect_rejected '压缩合并与原树不一致' push
snapshot "$base" "$tree"
merged_pr "$head"
expect_rejected '其他提交对应的发布 PR' push
git update-ref HEAD "$(commit_tree -p "$base" -p "$head")"
GITHUB_SHA=$(git rev-parse HEAD)
merged_pr "$GITHUB_SHA"
expect_rejected '主线发布不能使用双亲合并提交' push

event "$base" "$head" tester "$GITHUB_REPOSITORY"
expect_rejected '人工修改清单'
event "$base" "$head" "$bot" fork/plugins
expect_rejected '同名外部分支'
newbase=$(git commit-tree "$(git rev-parse "$base^{tree}")" -m newer -p "$base")
git update-ref HEAD "$(commit_tree -p "$newbase" -p "$head")"
event "$newbase" "$head" "$bot" "$GITHUB_REPOSITORY"
expect_rejected '基线过期'
manifest 1.2.0
mixed=$(commit_tree -p "$base")
git update-ref HEAD "$(commit_tree -p "$base" -p "$mixed")"
event "$base" "$mixed" "$bot" "$GITHUB_REPOSITORY"
expect_rejected '夹带业务变更'
echo '发布计划、同仓身份和过期合并校验通过'
