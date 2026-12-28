// Package issue 把群里的反馈整理成 issue 草稿，等管理员确认后提交。
package issue

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/form"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/redact"
)

// 草稿走到哪一步。
const (
	// Working 正在读消息和整理。
	Working = "working"
	// Open 整理好了，可以改，也可以提交。
	Open = "open"
	// Posting 正在提交。进程中断后会停在这里，再提交时先核对有没有写进去。
	Posting = "posting"
	Posted  = "posted"
	Dropped = "dropped"
)

// 愿不愿意把自己说的话公开。
const (
	Agreed  = "yes"
	Refused = "no"
)

// Draft 是一份草稿。里面只有遮过的文字，没有遮过的不保存。
type Draft struct {
	ID            string         `json:"id"`
	State         string         `json:"state"`
	Repo          string         `json:"repo"`
	Room          plugin.RoomRef `json:"room"`
	RepoID        int64          `json:"repo_id,omitempty"`
	RepoPrivate   bool           `json:"repo_private,omitempty"`
	RequirePublic bool           `json:"require_public,omitempty"`
	// MadePrivate 记录私有草稿。不论设置是否免问，转为公开时都必须取得同意。
	MadePrivate bool `json:"made_private,omitempty"`
	Organizing  bool `json:"organizing,omitempty"`
	LocalOnly   bool `json:"local_only,omitempty"`
	Material    int  `json:"material,omitempty"`
	// ModelSources 包括可能影响模型输出、但未必被模型保留的材料作者。
	ModelSources []int `json:"model_sources,omitempty"`
	// RoomName 是当时的群名。
	RoomName string `json:"room_name,omitempty"`
	// Seed 是被回复的那条消息，按时间整理时是最早有关的一条。
	Seed             string    `json:"seed"`
	CommandMediaLine string    `json:"command_media_line,omitempty"`
	Created          time.Time `json:"created"`
	Updated          time.Time `json:"updated"`

	People []Party `json:"people"`
	// Starter 和 Reporter 是 People 里的位置：谁发的命令，谁遇到的问题。
	Starter  int    `json:"starter"`
	Reporter int    `json:"reporter"`
	Lines    []Line `json:"lines"`

	Form   form.Template     `json:"form"`
	Title  string            `json:"title"`
	Values map[string]string `json:"values,omitempty"`
	Labels []string          `json:"labels,omitempty"`
	// Sheet 在上面几项变了以后加一，页面上的表单靠它知道要换成新的内容。
	Sheet int `json:"sheet,omitempty"`
	// Seen 是从图里读出来的栏目，要请管理员核对。
	Seen    []string `json:"seen,omitempty"`
	Media   []Media  `json:"media,omitempty"`
	Uploads []Upload `json:"uploads,omitempty"`
	Files   []File   `json:"files,omitempty"`
	// Private 表示说的像是安全问题，不能直接公开。
	Private  bool      `json:"private,omitempty"`
	Similar  []Similar `json:"similar,omitempty"`
	Searched bool      `json:"searched,omitempty"`
	// Target 不为 0 时追加到这个 issue，不新建。
	Target int `json:"target,omitempty"`

	// Card 是群里那条说明进度的消息，Rounds 是问过几次缺什么。
	Card   string `json:"card,omitempty"`
	Rounds int    `json:"rounds,omitempty"`
	// Note 说明整理或提交时出了什么问题。
	Note string `json:"note,omitempty"`

	Number int    `json:"number,omitempty"`
	URL    string `json:"url,omitempty"`
	// Receipt 只在原群成功收到提交结果后记录。
	Receipt bool `json:"receipt,omitempty"`
}

// Party 是话被收进来的一个人。
type Party struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Username string `json:"username,omitempty"`
	// Alias 是写进草稿的代号。
	Alias string `json:"alias"`
	// Consent 为空表示还没回答。
	Consent string `json:"consent,omitempty"`
	Model   string `json:"model,omitempty"`
}

// Line 是收进来的一条消息。
type Line struct {
	ID   string `json:"id"`
	By   int    `json:"by"`
	At   int64  `json:"at"`
	Text string `json:"text"`
	// Reply 是回复的那一条的编号。
	Reply      string `json:"reply,omitempty"`
	Supplement bool   `json:"supplement,omitempty"`
}

// Media 是一张图片或一段视频，存在插件的文件夹里，提交或放弃后删掉。
type Media struct {
	Line string `json:"line"`
	By   int    `json:"by"`
	// Name 是文件名，不含原来的名字。
	Name  string `json:"name"`
	MIME  string `json:"mime"`
	Size  int    `json:"size"`
	Video bool   `json:"video,omitempty"`
	// Pick 是管理员勾选了它。
	Pick bool `json:"pick,omitempty"`
	// URL 是传到 GitHub 以后的网址，有了就不再传第二次。
	URL string `json:"url,omitempty"`
}

// Upload 记录一次可能无法撤回的远端上传，即使从草稿去掉附件也保留。
type Upload struct {
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}

// File 是群友发的日志这类文本文件，内容已经遮过。
type File struct {
	Line string `json:"line"`
	By   int    `json:"by"`
	Name string `json:"name"`
	Text string `json:"text"`
}

// Similar 是可能重复的 issue。
type Similar struct {
	Number int     `json:"number"`
	Title  string  `json:"title"`
	State  string  `json:"state"`
	URL    string  `json:"url"`
	Score  float64 `json:"score"`
}

// Missing 列出还缺的必填栏目。
func (d *Draft) Missing() []form.Field { return d.Form.Missing(d.Values) }

// asks 是可以去问群友的栏目。勾选框多是声明，要管理员自己勾。
func (d *Draft) asks() []form.Field {
	return slices.DeleteFunc(d.Missing(), func(f form.Field) bool { return f.Kind == form.Checkboxes })
}

// Silent 列出还没回答愿不愿意公开的人。
func (d *Draft) Silent() []Party {
	if !d.RequirePublic {
		return nil
	}
	return d.unapproved()
}

func (d *Draft) unapproved() []Party {
	var out []Party
	for i, p := range d.People {
		if d.spoke(i) && p.Consent != Agreed {
			out = append(out, p)
		}
	}
	return out
}

func (d *Draft) party(id string) int {
	return slices.IndexFunc(d.People, func(p Party) bool { return p.ID == id })
}

// spoke 表示草稿里用到了他说的话。名字要遮住的人不一定用到了。
func (d *Draft) spoke(i int) bool {
	return i >= 0 && (slices.Contains(d.ModelSources, i) || slices.ContainsFunc(d.Lines, func(l Line) bool { return l.By == i }))
}

func (d *Draft) modelPeople() []Party {
	if d.LocalOnly {
		return nil
	}
	var out []Party
	for i, p := range d.People {
		if p.Model == "" && slices.ContainsFunc(d.Lines, func(l Line) bool { return l.By == i && (d.Organizing || l.Supplement) }) {
			out = append(out, p)
		}
	}
	return out
}

// join 返回这个人在 People 里的位置，没有时加进去。
func (d *Draft) join(p plugin.ChatPerson) int {
	if i := d.party(p.ID); i >= 0 {
		return i
	}
	d.People = append(d.People, Party{ID: p.ID, Name: p.Name, Username: p.Username, Alias: "用户" + strconv.Itoa(len(d.People)+1)})
	return len(d.People) - 1
}

// mask 遮住文字里不能公开的内容和所有人的名字。
func (d *Draft) mask(s string) string {
	alias := map[string]string{}
	for _, p := range d.People {
		alias[p.Name] = p.Alias
	}
	return redact.Names(redact.Text(s), alias)
}

// heading 让标题只有一行，不超过 GitHub 的上限。
func heading(s string) string {
	return Clip(strings.Join(strings.Fields(s), " "), 200)
}

// Clip 截短文字，n 是最多几个字。
func Clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
