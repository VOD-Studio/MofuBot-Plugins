#!/usr/bin/env bash
# 校验 GitHub Release 正文生成：单语中文、包含分条详情、首次发布合并历史版本、附带安装与变更对比信息。
set -euo pipefail

builder=$PWD/scripts/release-notes.sh
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

cat > "$work/notes.json" <<'EOF'
{
  "1.4.0": {
    "min_mofubot": "0.2.35",
    "en": "Adds PR review summaries in chat.",
    "zh": "新增 PR 评审摘要，在群里直接查看变更要点。",
    "ja": "チャットで PR レビューの要約を確認できるようになりました。",
    "details": [
      "新增 `/pr` 命令，按编号查看改动范围、检查状态与评审结论。",
      "仓库通知支持过滤草稿 PR。"
    ]
  },
  "1.3.0": {
    "min_mofubot": "0.2.35",
    "en": "Answers questions from docs.",
    "zh": "新增 /docs，从文档里回答问题并注明出处。",
    "ja": "文書から出典付きで答えます。"
  },
  "1.0.0": {
    "min_mofubot": "0.2.35",
    "en": "Draft GitHub issues from chat.",
    "zh": "回复消息发 /issue 整理成草稿。",
    "ja": "/issue で下書きを作ります。"
  }
}
EOF

# 1. 常规升级：只包含当前版本的中文摘要、details 分条和对比链接，不含英文重复内容。
cat > "$work/releases-prev.json" <<'EOF'
[
  {"tag_name": "github/v1.3.0", "draft": false},
  {"tag_name": "github/v1.4.0", "draft": true},
  {"tag_name": "weather/v2.0.3", "draft": false}
]
EOF

out=$(bash "$builder" github 1.4.0 "$work/notes.json" "$work/releases-prev.json" deadbeef01234567 VOD-Studio/MofuBot-Plugins)
expected=$(cat <<'EOF'
新增 PR 评审摘要，在群里直接查看变更要点。

### 更新内容

- 新增 `/pr` 命令，按编号查看改动范围、检查状态与评审结论。
- 仓库通知支持过滤草稿 PR。

### 安装与变更

- 最低 MofuBot 版本：`0.2.35`
- 安装包：`github-1.4.0.zip`（SHA256 `deadbeef01234567`）
- 完整变更：[github/v1.3.0...github/v1.4.0](https://github.com/VOD-Studio/MofuBot-Plugins/compare/github/v1.3.0...github/v1.4.0)
EOF
)
if [[ $out != "$expected" ]]; then
    echo "常规升级正文不符合预期：" >&2
    diff -u <(printf '%s\n' "$expected") <(printf '%s\n' "$out") >&2 || true
    exit 1
fi

# 2. 首次发布且包含多个未发布版本记录（例如直接发 1.4.0）：合并全部未发布版本，不输出对比链接。
echo '[]' > "$work/releases-empty.json"
out=$(bash "$builder" github 1.4.0 "$work/notes.json" "$work/releases-empty.json" deadbeef01234567 VOD-Studio/MofuBot-Plugins)
expected=$(cat <<'EOF'
### 更新内容

#### 1.4.0

新增 PR 评审摘要，在群里直接查看变更要点。

- 新增 `/pr` 命令，按编号查看改动范围、检查状态与评审结论。
- 仓库通知支持过滤草稿 PR。

#### 1.3.0

- 新增 /docs，从文档里回答问题并注明出处。

#### 1.0.0

- 回复消息发 /issue 整理成草稿。

### 安装与变更

- 最低 MofuBot 版本：`0.2.35`
- 安装包：`github-1.4.0.zip`（SHA256 `deadbeef01234567`）
EOF
)
if [[ $out != "$expected" ]]; then
    echo "首次发布多版本汇总正文不符合预期：" >&2
    diff -u <(printf '%s\n' "$expected") <(printf '%s\n' "$out") >&2 || true
    exit 1
fi

# 3. 首次发布单版本且无 min_mofubot：省略最低版本与对比链接。
cat > "$work/single.json" <<'EOF'
{
  "1.0.0": {
    "en": "Weather lookup",
    "zh": "查询城市天气与预报。",
    "ja": "天気を調べます。",
    "details": [
      "支持 `/weather` 查询实时天气与未来三天预报。"
    ]
  }
}
EOF
out=$(bash "$builder" weather 1.0.0 "$work/single.json" "$work/releases-empty.json" 112233 VOD-Studio/MofuBot-Plugins)
expected=$(cat <<'EOF'
查询城市天气与预报。

### 更新内容

- 支持 `/weather` 查询实时天气与未来三天预报。

### 安装与变更

- 安装包：`weather-1.0.0.zip`（SHA256 `112233`）
EOF
)
if [[ $out != "$expected" ]]; then
    echo "首次发布单版本正文不符合预期：" >&2
    diff -u <(printf '%s\n' "$expected") <(printf '%s\n' "$out") >&2 || true
    exit 1
fi

echo '发布正文生成校验通过'
