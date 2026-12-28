#!/bin/sh
# 首次推送 main 后由仓库管理员执行。只更新本仓库同名的规则集。
set -eu
cd "$(dirname "$0")/.."
repo=repos/VOD-Studio/MofuBot-Plugins
gh api "$repo/branches/main" --silent
# 旧仓库可能只开放合并提交。先让仓库支持压缩合并，再收紧主线规则。
gh api -X PATCH "$repo" -F allow_squash_merge=true --silent
for file in .github/rulesets/*.json; do
    name=$(jq -r .name "$file")
    id=$(gh api "$repo/rulesets?includes_parents=false&per_page=100" | jq -r --arg name "$name" '.[] | select(.name == $name) | .id')
    if [ -n "$id" ]; then
        gh api -X PUT "$repo/rulesets/$id" --input "$file" --silent
    else
        gh api -X POST "$repo/rulesets" --input "$file" --silent
    fi
done
gh api -X PATCH "$repo" --silent --input - <<'JSON'
{
  "default_branch": "main",
  "delete_branch_on_merge": true,
  "allow_merge_commit": false,
  "allow_squash_merge": true,
  "squash_merge_commit_title": "PR_TITLE",
  "squash_merge_commit_message": "BLANK",
  "allow_rebase_merge": false,
  "security_and_analysis": {
    "secret_scanning": {"status": "enabled"},
    "secret_scanning_push_protection": {"status": "enabled"}
  }
}
JSON
# 创建发布 PR 与批准评审共用一个仓库开关。工作流只创建、刷新，不批准或合并。
gh api -X PUT "$repo/actions/permissions/workflow" -f default_workflow_permissions=read -F can_approve_pull_request_reviews=true --silent
gh api -X PUT "$repo/actions/permissions/fork-pr-contributor-approval" -f approval_policy=all_external_contributors --silent
for setting in private-vulnerability-reporting vulnerability-alerts automated-security-fixes immutable-releases; do
    gh api -X PUT "$repo/$setting" --silent
done
gh api "$repo/pages" --silent 2>/dev/null || gh api -X POST "$repo/pages" -f build_type=workflow --silent
gh api -X PATCH "$repo/code-scanning/default-setup" -f state=configured --silent
