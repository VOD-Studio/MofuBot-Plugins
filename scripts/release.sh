#!/usr/bin/env bash
# 预览只列本次构建的包。正式发布还会核对每个沿用的 Release，生成完整目录。
set -euo pipefail
case ${1:-} in
    --publish|--preview) mode=$1 ;;
    *) echo '用法：release.sh --preview | --publish' >&2; exit 2 ;;
esac
repo=VOD-Studio/MofuBot-Plugins
base=https://github.com/$repo
mkdir -p dist/pages
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
if [[ $mode == --publish ]]; then
    [[ $GITHUB_REPOSITORY == "$repo" && $GITHUB_REF == refs/heads/main && $GITHUB_REF_PROTECTED == true ]]
    gh api --paginate "repos/$repo/releases?per_page=100" | jq -s 'add' > "$work/releases.json"
fi

# 从 GitHub 收到的摘要要和本次验证过的包相同，不能用同名资产覆盖已发布的版本。
asset_sum() {
    jq -er --arg name "$file" '.assets[] | select(.name == $name and .state == "uploaded") | .digest | capture("^sha256:(?<sum>[0-9a-f]{64})$").sum' <<< "$1"
}

publish() {
    local release draft target remote
    release=$(jq -c --arg tag "$tag" '.[] | select(.tag_name == $tag)' "$work/releases.json")
    if [[ -z $release ]]; then
        [[ -n $sum ]] || { echo "缺少 $tag 的发布包" >&2; exit 1; }
        release=$(gh api -X POST "repos/$repo/releases" -F draft=true -f tag_name="$tag" \
            -f target_commitish="$GITHUB_SHA" -f name="$(jq -r '.name + " " + .version' "$manifest")" \
            -f body="$(jq -r .description "$manifest")")
    fi
    draft=$(jq -er '.id' <<< "$release")
    if [[ $(jq -r .draft <<< "$release") == true ]]; then
        target=$(jq -er .target_commitish <<< "$release")
        [[ $target == "$GITHUB_SHA" && -n $sum ]] || { echo "$tag 的草稿与本次提交不符" >&2; exit 1; }
        if [[ $(jq '.assets | length' <<< "$release") == 0 ]]; then
            gh release upload "$tag" "dist/$file" --repo "$repo" >&2
            release=$(gh api "repos/$repo/releases/$draft")
        fi
        [[ $(asset_sum "$release") == "$sum" ]] || { echo "$tag 的草稿校验失败" >&2; exit 1; }
        release=$(gh api -X PATCH "repos/$repo/releases/$draft" -F draft=false -f make_latest=false)
    fi
    remote=$(asset_sum "$release")
    [[ -z $sum || $sum == "$remote" ]] || { echo "$tag 的安装包与已发布内容不同" >&2; exit 1; }
    sum=$remote
}

for manifest in plugins/*/plugin.json; do
    id=$(jq -er '.id | select(test("^[a-z][a-z0-9-]{1,30}$"))' "$manifest")
    version=$(jq -er '.version | select(test("^[0-9]+[.][0-9]+[.][0-9]+$"))' "$manifest")
    [[ $manifest == "plugins/$id/plugin.json" ]]
    tag="$id/v$version"
    file="$id-$version.zip"
    sum=$(awk -v file="$file" '$2 == file {print $1}' dist/SHA256SUMS)
    if [[ -n $sum ]]; then
        [[ $sum =~ ^[a-f0-9]{64}$ ]]
        (cd dist && printf '%s  %s\n' "$sum" "$file" | shasum -a 256 -c -)
        unzip -p "dist/$file" plugin.json | jq -e --arg id "$id" --arg v "$version" \
            '.id == $id and .version == $v and .protocol == 1 and (.platforms | has("linux/amd64"))' >/dev/null
    elif [[ $mode == --preview ]]; then
        continue
    fi
    if [[ $mode == --publish ]]; then publish; fi
    jq -c --arg sum "$sum" --arg home "$base/tree/$tag/plugins/$id" --arg url "$base/releases/download/$id%2Fv$version/$file" \
        '{id,name,version,description,author,homepage:$home,download:$url,sha256:$sum}' "$manifest" >> "$work/offers.jsonl"
done
if [[ $mode == --publish ]]; then test -s "$work/offers.jsonl"; fi
touch "$work/offers.jsonl"
jq -s '{plugins:.}' "$work/offers.jsonl" > dist/pages/index.json
