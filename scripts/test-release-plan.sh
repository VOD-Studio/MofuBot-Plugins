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
reject() {
    if GITHUB_EVENT_NAME=pull_request bash "$plan" > /dev/null 2>&1; then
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
reject '不含清单的发布分支'
bash "$plan" --versions > releases.json
head=$(commit_tree -p "$base")
git update-ref HEAD "$(commit_tree -p "$base" -p "$head")"
bot='github-actions[bot]'
event "$base" "$head" "$bot" "$GITHUB_REPOSITORY"
expect pull_request release
event "$base" "$head" tester "$GITHUB_REPOSITORY"
reject '人工修改清单'
event "$base" "$head" "$bot" fork/plugins
reject '同名外部分支'
newbase=$(git commit-tree "$(git rev-parse "$base^{tree}")" -m newer -p "$base")
git update-ref HEAD "$(commit_tree -p "$newbase" -p "$head")"
event "$newbase" "$head" "$bot" "$GITHUB_REPOSITORY"
reject '基线过期'
manifest 1.2.0
mixed=$(commit_tree -p "$base")
git update-ref HEAD "$(commit_tree -p "$base" -p "$mixed")"
event "$base" "$mixed" "$bot" "$GITHUB_REPOSITORY"
reject '夹带业务变更'
echo '发布计划、同仓身份和过期合并校验通过'
