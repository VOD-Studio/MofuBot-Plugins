#!/usr/bin/env bash
# 直接用 go.mod 固定的宿主及其测试后台，只安装本次校验过的 ZIP。
set -euo pipefail
root=$(pwd -P)
[[ -s dist/SHA256SUMS ]] || exit 0
host=$(go list -m -f '{{.Dir}}' github.com/VOD-Studio/mofubot)
[[ -d $host/internal/app ]]
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# Go 不允许 overlay 覆盖模块缓存。复制到独立目录，不修改缓存中的宿主或依赖。
cp -R "$host" "$work/host"
chmod -R u+w "$work/host"
cp "$(dirname "$0")/testdata/host_test.go" "$work/host/internal/app/official_plugins_test.go"
export MOFU_PACKAGES=$root/dist
(cd "$work/host" && go test -mod=readonly -count=1 -timeout=90s -run '^TestOfficialArchives$' -v ./internal/app)
