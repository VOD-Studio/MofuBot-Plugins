#!/usr/bin/env bash
# preview 只验证新包；catalog 只读核对已发布的版本；只有 publish 能写入 GitHub。
set -euo pipefail
case ${1:-} in
    --publish|--preview|--catalog) mode=$1 ;;
    *) echo '用法：release.sh --preview | --catalog | --publish' >&2; exit 2 ;;
esac
script_dir=$(cd "$(dirname "$0")" && pwd)
repo=VOD-Studio/MofuBot-Plugins
base=https://github.com/$repo
mkdir -p dist/pages
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
if [[ $mode == --publish ]]; then
    [[ $GITHUB_REPOSITORY == "$repo" && $GITHUB_REF == refs/heads/main && $GITHUB_REF_PROTECTED == true ]]
    [[ $GITHUB_SHA == "$(git rev-parse HEAD)" ]]
    cmp releases.json <(bash scripts/release-plan.sh --versions)
    if [[ -s dist/SHA256SUMS ]]; then
        [[ $GITHUB_EVENT_NAME == push ]]
    fi
fi
echo '[]' > "$work/releases.json"
if [[ $mode != --preview ]]; then
    gh api --paginate "repos/$repo/releases?per_page=100" | jq -s 'add' > "$work/releases.json"
fi

# 从 GitHub 收到的摘要要和本次验证过的包相同，不能用同名资产覆盖已发布的版本。
asset_sum() {
    jq -er --arg name "$file" '.assets[] | select(.name == $name and .state == "uploaded") | .digest | capture("^sha256:(?<sum>[0-9a-f]{64})$").sum' <<< "$1"
}

reconcile() {
    local release draft target remote legacy
    release=$(jq -c --arg tag "$tag" '[.[] | select(.tag_name == $tag)] |
        if length > 1 then error("同名发布不止一个：" + $tag) else .[] end' "$work/releases.json")
    if [[ -z $release ]]; then
        [[ -n $sum ]] || { echo "缺少 $tag 的发布包" >&2; exit 1; }
        if [[ $mode == --catalog ]]; then return; fi
        release=$(gh api -X POST "repos/$repo/releases" -F draft=true -f tag_name="$tag" \
            -f target_commitish="$GITHUB_SHA" -f name="$(jq -r '(.locales.zh.name // .name) + " " + .version' "$manifest")" \
            -f body="$(bash "$script_dir/release-notes.sh" "$id" "$version" "$notes" "$work/releases.json" "$sum" "$repo")")
    fi
    draft=$(jq -er '.id' <<< "$release")
    target=$(jq -er .target_commitish <<< "$release")
    if [[ $(jq -r .draft <<< "$release") == true ]]; then
        if [[ $mode == --catalog ]]; then
            [[ -n $sum ]] || { echo "缺少 $tag 的草稿安装包" >&2; exit 1; }
            return
        fi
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
    legacy=$(awk -v file="$file" '$2 == file {print $1}' scripts/legacy.sha256)
    if [[ -n $legacy ]]; then
        [[ $remote == "$legacy" ]] || { echo "$tag 的首发包已改变" >&2; exit 1; }
    else
        jq -e '.immutable == true' <<< "$release" >/dev/null || { echo "$tag 未受不可变发布保护" >&2; exit 1; }
    fi
    if [[ $mode == --publish ]]; then
        [[ $(gh api "repos/$repo/commits/$id%2Fv$version" --jq .sha) == "$target" ]] ||
            { echo "$tag 的提交与发布记录不同" >&2; exit 1; }
    fi
    sum=$remote
    date=$(jq -er '.published_at[:10]' <<< "$release")
}

offer() {
    local manifest=$1 id version tag file notes date sum platform
    id=$(jq -er '.id | select(test("^[a-z][a-z0-9-]{1,30}$"))' "$manifest")
    version=$(jq -er '.version | select(test("^[0-9]+[.][0-9]+[.][0-9]+$"))' "$manifest")
    [[ $manifest == "plugins/$id/plugin.json" ]]
    tag="$id/v$version"
    file="$id-$version.zip"
    notes="plugins/$id/notes.json"
    date=$(date -u +%F)
    sum=$(awk -v file="$file" '$2 == file {print $1}' dist/SHA256SUMS)
    # notes.json 和 capabilities.json 已由打包步骤核对过。
    if [[ -n $sum ]]; then
        [[ $sum =~ ^[a-f0-9]{64}$ ]]
        (cd dist && printf '%s  %s\n' "$sum" "$file" | shasum -a 256 -c -)
        unzip -p "dist/$file" capabilities.json | cmp - "plugins/$id/capabilities.json"
        unzip -p "dist/$file" plugin.json | jq -e --slurpfile source "$manifest" '
            del(.command, .platforms) == ($source[0] | del(.command, .platforms)) and
            (.platforms | keys == ["darwin/amd64","darwin/arm64","linux/amd64","linux/arm64"])' >/dev/null
        for platform in darwin-amd64 darwin-arm64 linux-amd64 linux-arm64; do
            unzip -p "dist/$file" "plugin-$platform.cdx.json" |
                jq -e --arg os "${platform%-*}" --arg arch "${platform#*-}" '
                    .bomFormat == "CycloneDX" and (.components | length > 0) and
                    all(.metadata.component, .components[];
                        .purl | contains("?goarch=" + $arch + "&goos=" + $os + "&"))' >/dev/null
        done
    elif [[ $mode == --preview ]]; then
        return
    fi
    if [[ $mode != --preview ]]; then reconcile; fi
    # 外层的 version、download 和 sha256 留给只认一个版本的旧版 MofuBot。
    # 历史版本只列受不可变发布保护的，首发的 1.0.0 用了有 HTTP 安全问题的 Go，不再提供。
    jq -c --arg id "$id" --arg version "$version" --arg date "$date" --arg sum "$sum" --arg base "$base" \
        --slurpfile notes "$notes" --slurpfile capabilities "plugins/$id/capabilities.json" --slurpfile releases "$work/releases.json" '
        def offer($v; $day; $digest): {
            version: $v, date: $day,
            download: "\($base)/releases/download/\($id)%2Fv\($v)/\($id)-\($v).zip", sha256: $digest
        } + ($notes[0][$v] // {} |
            (if .en then {notes: .en, notes_locales: {zh, ja}} else {} end) +
            (if .min_mofubot then {min_mofubot} else {} end));
        offer($version; $date; $sum) as $current |
        [$releases[0][] | select(.immutable == true and .draft == false and (.tag_name | startswith($id + "/v"))) |
            (.tag_name | ltrimstr($id + "/v")) as $v | select($v != $version) |
            offer($v; .published_at[:10]; .assets[] | select(.name == "\($id)-\($v).zip") | .digest | ltrimstr("sha256:"))
        ] as $history |
        {id, name, version, description, locales, icon, author, homepage: "\($base)/tree/\($id)/v\($version)/plugins/\($id)",
            network, capabilities: $capabilities[0], download: $current.download, sha256: $sum,
            versions: ([$current] + ($history | sort_by(.version | split(".") | map(tonumber)) | reverse))}
        + (if .pages then {pages} else {} end)
        + (if .ui then {ui} else {} end)
        + (if .permissions then {permissions} else {} end)
        + (if .requires then {requires} else {} end)
        + (if .channels then {channels} else {} end)
        + (if .min_mofubot then {min_mofubot} else {} end)
    ' "$manifest" > "$work/$id.jsonl"
}

# 每个插件有独立的标签、草稿和摘要。限制并发，失败时等同批请求结束，不部署残缺目录。
pids=()
join() {
    local pid failed=0
    for pid in "${pids[@]}"; do wait "$pid" || failed=1; done
    pids=()
    return "$failed"
}
for manifest in plugins/*/plugin.json; do
    offer "$manifest" &
    pids+=("$!")
    if (( ${#pids[@]} == 3 )); then join; fi
done
if (( ${#pids[@]} )); then join; fi
if [[ $mode == --preview ]]; then touch "$work/empty.jsonl"; fi
jq -s '{plugins:sort_by(.id)}' "$work"/*.jsonl > dist/pages/index.json
if [[ -n ${GITHUB_STEP_SUMMARY:-} ]]; then
    printf '### %s\n\n' "$mode" >> "$GITHUB_STEP_SUMMARY"
    jq -r '.plugins[] | "- \(.name) `\(.version)` · `\(.sha256)`"' dist/pages/index.json >> "$GITHUB_STEP_SUMMARY"
fi
