#!/usr/bin/env bash
# 按插件的 notes.json 与历史发布生成中文 GitHub Release 正文。
# 首次发布或跳过中间版本时合并未发布版本的记录，不再只显示最后一条或重复拼接中英文。
set -euo pipefail

if (( $# != 6 )); then
    echo '用法：release-notes.sh <id> <version> <notes.json> <releases.json> <sha256> <repo>' >&2
    exit 2
fi
id=$1
version=$2
notes=$3
releases=$4
sha256=$5
repo=$6

jq -er --arg id "$id" --arg version "$version" --arg sha256 "$sha256" --arg repo "$repo" \
    --slurpfile releases "$releases" '
    def semver: split(".") | map(tonumber);
    def is_semver: test("^[0-9]+\\.[0-9]+\\.[0-9]+$");

    (.[$version] // error("notes.json 缺少版本：" + $version)) as $current |
    ($releases[0]
        | map(select(.draft == false and (.tag_name | startswith($id + "/v"))))
        | map(.tag_name | ltrimstr($id + "/v"))
        | map(select(is_semver))
        | map(select((. | semver) < ($version | semver)))
        | sort_by(semver)
        | last // "") as $prev |
    (to_entries
        | map(select(.key | is_semver))
        | map(select((.key | semver) <= ($version | semver)))
        | map(select($prev == "" or (.key | semver) > ($prev | semver)))
        | sort_by(.key | semver)
        | reverse) as $entries |

    (if ($entries | length) == 1 then
        [$current.zh]
        + (if ($current.details // [] | length) > 0 then
            ["", "### 更新内容", ""] + ($current.details | map("- " + .))
          else [] end)
    else
        ["### 更新内容"]
        + ($entries | map(
            ["", "#### " + .key, ""]
            + (if (.value.details // [] | length) > 0 then
                [.value.zh, ""] + (.value.details | map("- " + .))
              else
                ["- " + .value.zh]
              end)
          ) | add)
    end) as $body |

    ([
        (if ($current.min_mofubot // "") != "" then
            "- 最低 MofuBot 版本：`\($current.min_mofubot)`"
        else empty end),
        (if $sha256 != "" then
            "- 安装包：`\($id)-\($version).zip`（SHA256 `\($sha256)`）"
        else empty end),
        (if $prev != "" then
            "- 完整变更：[\($id)/v\($prev)...\($id)/v\($version)](https://github.com/\($repo)/compare/\($id)/v\($prev)...\($id)/v\($version))"
        else empty end)
    ]) as $meta |

    ($body + (if ($meta | length) > 0 then ["", "### 安装与变更", ""] + $meta else [] end))
    | join("\n")
' "$notes"
