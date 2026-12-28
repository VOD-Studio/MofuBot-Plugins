// Package rules 判断一条群消息像不像广告。只看给它的内容，不联网，也不动手处罚。
package rules

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// looks 把长得一样的俄文、希腊文字母换成拉丁字母，广告常这样躲过关键词。
var looks = pairs("аa", "вb", "еe", "ѕs", "іi", "јj", "кk", "мm", "нh", "оo", "рp", "сc", "тt", "уy", "хx", "ԁd", "ɡg", "ⅼl",
	"αa", "βb", "εe", "ιi", "κk", "νv", "οo", "ρp", "τt", "υu", "χx", "➕+", "✚+", "✖x",
	// 常见的繁体和换字
	"職职", "結结", "賺赚", "錢钱", "紅红", "領领", "費费", "聯联", "繫系", "係系", "掃扫", "碼码", "號号", "業业", "單单", "帶带", "穩稳", "盤盘", "賭赌", "彩彩",
	"開开", "戶户", "線线", "優优", "團团", "隊队", "資资", "財财", "貸贷", "萬万", "點点", "擊击", "網网", "電电", "報报", "飛飞", "機机", "羣群", "請请", "諮咨", "詢询")

func pairs(list ...string) map[rune]rune {
	out := make(map[rune]rune, len(list))
	for _, p := range list {
		r := []rune(p)
		out[r[0]] = r[1]
	}
	return out
}

// Fold 统一全角、大小写、花体和长得一样的字母，去掉看不见的字符。
func Fold(text string) string {
	var out strings.Builder
	for _, r := range norm.NFKC.String(text) {
		r = unicode.ToLower(r)
		if unicode.In(r, unicode.Mn, unicode.Cf, unicode.Me) || r == 'ㅤ' || r == '\u115f' {
			continue
		}
		if v, ok := looks[r]; ok {
			r = v
		}
		out.WriteRune(r)
	}
	return out.String()
}

func word(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '+' || r == '@' }

// ends 是隔开两句话的符号，两边不会拼成一个词。
func ends(r rune) bool {
	return strings.ContainsRune("\n,.!?;:，。！？；：、()（）「」“”\"'", r)
}

// Join 把故意拆开的字拼回去，例如“兼 职”“加·薇·信”“t . m e”。只拼有一边是单个字的，免得正常的空格也拼在一起。
func Join(folded string) string {
	type piece struct {
		text string
		size int
	}
	var words []piece
	var gaps []string // gaps[i] 在 words[i] 前面
	gap, current, size := "", "", 0
	flush := func() {
		if size > 0 {
			words = append(words, piece{current, size})
			gaps = append(gaps, gap)
			gap, current, size = "", "", 0
		}
	}
	for _, r := range folded {
		if word(r) {
			current += string(r)
			size++
			continue
		}
		flush()
		gap += string(r)
	}
	flush()
	var out strings.Builder
	for i, w := range words {
		single := i > 0 && (w.size == 1 || words[i-1].size == 1)
		// 一个字后面跟着标点再跟一个字的，不是断句。
		both := i > 0 && w.size == 1 && words[i-1].size == 1
		if !single || len([]rune(gaps[i])) > 3 || !both && strings.IndexFunc(gaps[i], ends) >= 0 || strings.Contains(gaps[i], "\n\n") {
			out.WriteString(gaps[i])
		} else if last := words[i-1].text; last[len(last)-1] < utf8.RuneSelf && w.text[0] < utf8.RuneSelf {
			// 拆开写的网址要留着点和斜线。
			for _, mark := range []string{".", "/"} {
				if strings.Contains(gaps[i], mark) {
					out.WriteString(mark)
				}
			}
		}
		out.WriteString(w.text)
	}
	out.WriteString(gap)
	return out.String()
}
