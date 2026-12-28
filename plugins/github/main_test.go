package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/plugintest"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/docs"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/follow"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
)

// hub 是假的 GitHub。
type hub struct {
	mu       sync.Mutex
	issues   []gh.Issue
	labels   []string
	comments []string
	uploads  []string
	// lose 为真时写进去了，但回应断在路上。
	lose           bool
	private        bool
	refuse         int
	uploadAttempts []string
	rejectUpload   int
	searches       []string
	requests       int
	beforeRepo     func()
	// talk 是 issue 下面的评论。
	talk          map[string][]gh.Issue
	releases      []gh.Release
	runs          []gh.Run
	actionsStatus int
	// down 表示搜索暂时用不了。
	down bool
	// found 按搜索条件里的词返回数量。
	found map[string]int
	// files 是仓库里的文件，wiki 是 Wiki 的页面，blobs 数下载了几次。
	files, wiki map[string]string
	blobs       int
	// since 是上次从什么时候看起，query 是上次搜的条件。
	since, query string
	*httptest.Server
}

func newHub(t *testing.T) *hub {
	h := &hub{labels: []string{"bug", "needs-triage", "enhancement"}, issues: []gh.Issue{
		{Number: 7, Title: "[vpn] 切换网络后断开连接", State: "open", URL: "https://github.com/o/app/issues/7"},
		{Number: 5, Title: "[ui] 深色模式看不清", State: "closed", URL: "https://github.com/o/app/issues/5"},
	}}
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
	mux.HandleFunc("GET /repos/o/app", func(w http.ResponseWriter, _ *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.requests++
		if h.beforeRepo != nil {
			h.beforeRepo()
		}
		reply(w, map[string]any{"id": 42, "full_name": "o/app", "private": h.private, "has_issues": true, "has_wiki": true, "default_branch": "dev", "permissions": map[string]bool{"push": true}})
	})
	mux.HandleFunc("GET /repos/o/app/contents/.github/ISSUE_TEMPLATE", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, []map[string]any{{"name": "bug_report.yml", "type": "file"}, {"name": "config.yml", "type": "file"}, {"name": "feature_request.yml", "type": "file"}})
	})
	mux.HandleFunc("GET /repos/o/app/contents/.github/ISSUE_TEMPLATE/{name}", func(w http.ResponseWriter, r *http.Request) {
		raw, err := os.ReadFile(filepath.Join("internal/form/testdata", r.PathValue("name")))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		reply(w, map[string]any{"content": raw})
	})
	mux.HandleFunc("GET /repos/o/app/labels", func(w http.ResponseWriter, _ *http.Request) {
		var out []map[string]string
		for _, l := range h.labels {
			out = append(out, map[string]string{"name": l})
		}
		reply(w, out)
	})
	mux.HandleFunc("GET /repos/o/app/issues", func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if since := r.URL.Query().Get("since"); since != "" { // 从旧到新分页
			h.since = since
			from, _ := time.Parse(time.RFC3339, since)
			list := slices.DeleteFunc(slices.Clone(h.issues), func(v gh.Issue) bool { return v.Updated.Before(from) })
			slices.SortStableFunc(list, func(a, b gh.Issue) int { return a.Updated.Compare(b.Updated) })
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			reply(w, list[min(len(list), (page-1)*100):min(len(list), page*100)])
			return
		}
		if page, _ := strconv.Atoi(r.URL.Query().Get("page")); page > 0 {
			size, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
			reply(w, h.issues[min(len(h.issues), (page-1)*size):min(len(h.issues), page*size)])
			return
		}
		reply(w, h.issues)
	})
	mux.HandleFunc("GET /repos/o/app/issues/{n}", func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		n, _ := strconv.Atoi(r.PathValue("n"))
		if i := slices.IndexFunc(h.issues, func(v gh.Issue) bool { return v.Number == n }); i >= 0 {
			reply(w, h.issues[i])
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("PATCH /repos/o/app/issues/{n}", func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		n, _ := strconv.Atoi(r.PathValue("n"))
		i := slices.IndexFunc(h.issues, func(v gh.Issue) bool { return v.Number == n })
		h.issues[i].State, h.issues[i].Reason = in["state"], in["state_reason"]
		reply(w, h.issues[i])
	})
	mux.HandleFunc("GET /repos/o/app/issues/{n}/comments", func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		list, page := h.talk[r.PathValue("n")], 1
		if v := r.URL.Query().Get("page"); v != "" {
			page, _ = strconv.Atoi(v)
		}
		reply(w, list[min(len(list), (page-1)*100):min(len(list), page*100)])
	})
	mux.HandleFunc("GET /repos/o/app/releases", func(w http.ResponseWriter, _ *http.Request) { reply(w, h.releases) })
	mux.HandleFunc("GET /user", func(w http.ResponseWriter, _ *http.Request) { reply(w, gh.User{Login: "mofu-bot"}) })
	mux.HandleFunc("GET /search/issues", func(w http.ResponseWriter, r *http.Request) {
		if h.down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		h.mu.Lock()
		h.query = r.URL.Query().Get("q")
		h.searches = append(h.searches, h.query)
		h.mu.Unlock()
		for k, n := range h.found {
			if strings.Contains(r.URL.Query().Get("q"), k) {
				reply(w, map[string]any{"total_count": n, "items": h.issues[:1]})
				return
			}
		}
		reply(w, map[string]any{"items": []gh.Issue{}})
	})
	mux.HandleFunc("GET /repos/o/app/git/trees/dev", func(w http.ResponseWriter, _ *http.Request) {
		out := []gh.File{}
		for name, text := range h.files {
			out = append(out, gh.File{Path: name, Type: "blob", SHA: hex.EncodeToString([]byte(name + text)), Size: int64(len(text))})
		}
		reply(w, map[string]any{"tree": out})
	})
	mux.HandleFunc("GET /repos/o/app/git/blobs/{sha}", func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.blobs++
		h.mu.Unlock()
		for name, text := range h.files {
			if hex.EncodeToString([]byte(name+text)) == r.PathValue("sha") {
				reply(w, map[string]any{"content": []byte(text)})
				return
			}
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("GET /wiki/o/app/{page}", func(w http.ResponseWriter, r *http.Request) {
		text, ok := h.wiki[strings.TrimSuffix(r.PathValue("page"), ".md")]
		if r.Header.Get("Authorization") != "" {
			t.Error("取 Wiki 不该带令牌")
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, text)
	})
	mux.HandleFunc("GET /repos/o/app/actions/runs", func(w http.ResponseWriter, r *http.Request) {
		if h.actionsStatus != 0 {
			w.WriteHeader(h.actionsStatus)
			return
		}
		if r.URL.Query().Get("branch") != "dev" {
			t.Error("看错了分支：" + r.URL.RawQuery)
		}
		if r.URL.Query().Get("created") == "" {
			t.Error("没有说从什么时候算起，会一直翻到最早的")
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		reply(w, map[string]any{"workflow_runs": h.runs[min(len(h.runs), (page-1)*100):min(len(h.runs), page*100)]})
	})
	mux.HandleFunc("POST /repos/o/app/issues", func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.refuse > 0 {
			w.WriteHeader(h.refuse)
			reply(w, map[string]any{"message": "Validation Failed"})
			return
		}
		var in gh.NewIssue
		_ = json.NewDecoder(r.Body).Decode(&in)
		n := 8 + len(h.issues)
		v := gh.Issue{Number: n, Title: in.Title, Body: in.Body, State: "open", Created: start.Add(time.Hour), URL: fmt.Sprintf("https://github.com/o/app/issues/%d", n)}
		v.Body += "\nLABELS " + strings.Join(in.Labels, ",")
		h.issues = append([]gh.Issue{v}, h.issues...)
		if h.lose {
			h.lose = false
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(http.StatusCreated)
		reply(w, v)
	})
	mux.HandleFunc("POST /repos/o/app/issues/{n}/comments", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Body string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		h.mu.Lock()
		defer h.mu.Unlock()
		h.comments = append(h.comments, r.PathValue("n")+"|"+in.Body)
		if h.lose {
			h.lose = false
			if h.talk == nil {
				h.talk = map[string][]gh.Issue{}
			}
			h.talk[r.PathValue("n")] = append(h.talk[r.PathValue("n")], gh.Issue{Body: in.Body, Created: start})
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(http.StatusCreated)
		reply(w, map[string]string{"html_url": "https://github.com/o/app/issues/7#issuecomment-1"})
	})
	mux.HandleFunc("POST /user-attachments/assets", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		defer h.mu.Unlock()
		h.uploadAttempts = append(h.uploadAttempts, r.URL.Query().Get("name"))
		if len(h.uploadAttempts) == h.rejectUpload {
			w.WriteHeader(http.StatusUnprocessableEntity)
			reply(w, map[string]any{"message": "Attachment rejected"})
			return
		}
		h.uploads = append(h.uploads, r.URL.Query().Get("repository_id")+" "+r.URL.Query().Get("content_type")+" "+strconv.Itoa(len(raw)))
		w.WriteHeader(http.StatusCreated)
		reply(w, map[string]string{"url": fmt.Sprintf("https://github.com/user-attachments/assets/a%d", len(h.uploads))})
	})
	h.Server = httptest.NewServer(mux)
	t.Cleanup(h.Close)
	return h
}

// count 等断在路上的那次请求也写完，再数有几个 issue。
func (h *hub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.issues)
}

// written 列出发出去的评论。
func (h *hub) written() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.comments)
}

func (h *hub) downloads() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.blobs
}

// group 是假的群。
type group struct {
	mu       sync.Mutex
	messages []plugin.ChatMessage
	files    map[string][]byte
	dir      string
	sent     []plugin.ChatSendParams
	edits    []plugin.ChatEditParams
	// model 按提示词回答。
	model   func(plugin.HostGenerateParams) string
	prompts []string
	images  [][]string
	// shy 表示机器人不能私聊别人。
	shy        bool
	extraRooms []plugin.ChatRoom
	failSend   func(plugin.ChatSendParams) bool
	failEdit   bool
}

var (
	room    = plugin.RoomRef{SiteID: "s", RoomID: "telegram:-1001"}
	private = plugin.RoomRef{SiteID: "s", RoomID: "telegram:1"}
)

func (g *group) host(_ context.Context, method string, raw json.RawMessage) (any, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch method {
	case plugin.MethodHostChatMessages:
		var in plugin.ChatMessagesParams
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		out := []plugin.ChatMessage{}
		for _, m := range g.messages {
			if len(in.IDs) > 0 && !slices.Contains(in.IDs, m.ID) || in.ReplyTo != "" && m.ReplyTo != in.ReplyTo || in.Album != "" && m.Album != in.Album ||
				in.From > 0 && m.SentAt < in.From || in.To > 0 && m.SentAt > in.To {
				continue
			}
			out = append(out, m)
		}
		return out, nil
	case plugin.MethodHostChatPeople:
		var in plugin.ChatPeopleParams
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		for _, m := range g.messages {
			if m.Room == in.Room && m.Sender.ID == in.ID {
				return []plugin.ChatPerson{m.Sender}, nil
			}
		}
		return []plugin.ChatPerson{}, nil
	case plugin.MethodHostChatMedia:
		var in plugin.ChatMediaParams
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		path := filepath.Join(g.dir, in.Ref)
		return plugin.Upload{ID: in.Ref, Path: path}, os.WriteFile(path, g.files[in.Ref], 0o600)
	case plugin.MethodHostChatSend:
		var in plugin.ChatSendParams
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		if in.Person != "" && g.shy {
			return nil, errShy
		}
		if g.failSend != nil && g.failSend(in) {
			return nil, errors.New("消息没有发出去")
		}
		g.sent = append(g.sent, in)
		return plugin.ChatSent{Room: in.Room, MessageID: strconv.Itoa(900 + len(g.sent))}, nil
	case plugin.MethodHostChatEdit:
		var in plugin.ChatEditParams
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		if g.failEdit {
			return nil, errors.New("消息没有更新")
		}
		g.edits = append(g.edits, in)
		return struct{}{}, nil
	case plugin.MethodHostScheduleSet:
		return plugin.ScheduleEntry{}, nil
	case plugin.MethodHostChatRooms:
		return append([]plugin.ChatRoom{{RoomRef: room, Name: "用户群", Platform: "Telegram"}, {RoomRef: private, Name: "站长", Platform: "Telegram", Direct: true}}, g.extraRooms...), nil
	case plugin.MethodHostGenerate:
		var in plugin.HostGenerateParams
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		g.prompts = append(g.prompts, in.Prompt)
		g.images = append(g.images, in.Images)
		if g.model == nil {
			return nil, errors.New("没有配模型")
		}
		return plugin.Result{Text: g.model(in)}, nil
	}
	return nil, errors.New("没有准备 " + method)
}

var start = time.Date(2026, 12, 28, 6, 0, 0, 0, time.UTC) // 上海 14:00

func said(id int, who, text string) plugin.ChatMessage {
	return plugin.ChatMessage{
		ID: strconv.Itoa(id), Room: room, RoomName: "用户群", Text: text, SentAt: start.Unix() + int64(id)*10,
		Sender: plugin.ChatPerson{ID: "telegram:" + who, Name: who},
	}
}

type bench struct {
	*testing.T
	*plugintest.Session
	hub   *hub
	group *group
	room  *plugintest.Room
	desk  *issue.Desk
	track *follow.Follow
	docs  *docs.Library
	now   time.Time
	store string
}

func setup(t *testing.T, messages ...plugin.ChatMessage) *bench {
	t.Helper()
	b := &bench{T: t, hub: newHub(t), group: &group{messages: messages, files: map[string][]byte{}, dir: t.TempDir()}}
	b.room = plugintest.NewRoom(t)
	b.room.RoomRef = room
	client := gh.New("token")
	client.API, client.Uploads, client.Raw = b.hub.URL, b.hub.URL, b.hub.URL
	b.now = start.Add(20 * time.Minute)
	b.desk, b.track, b.docs = &issue.Desk{GitHub: client, Now: func() time.Time { return b.now }}, &follow.Follow{}, &docs.Library{}
	b.store = t.TempDir()
	b.Session = plugintest.Start(t, newPlugin(b.desk, b.track, b.docs), plugintest.Options{Host: b.group.host, StoreDir: b.store})
	b.act("add", nil, map[string]any{"repo": "https://github.com/o/app"})
	b.act("rules", nil, map[string]any{"room:s|telegram:-1001": []any{"o/app"}, "who": "everyone", "ask": true})
	return b
}

func (b *bench) act(action string, args, form map[string]any) ui.Reply {
	b.Helper()
	if id, ok := args["id"].(string); ok && args["sheet"] == nil {
		d := b.only()
		if id != d.ID {
			b.Fatalf("未知草稿 %s", id)
		}
		args = b.review(d, args)
	}
	out, err := b.request(action, args, form)
	if err != nil {
		b.Fatalf("%s：%v", action, err)
	}
	b.track.Wait()
	b.docs.Wait()
	return out
}

func (b *bench) request(action string, args, form map[string]any) (ui.Reply, error) {
	b.Helper()
	out, err := b.Act(b.T.Context(), plugin.UIRequest{UI: "github", Lang: "zh", Viewer: plugin.Viewer{Audience: plugin.ForAdmin}, Action: action, Args: args, Form: form})
	b.desk.Wait()
	return out, err
}

func (b *bench) review(d *issue.Draft, extra map[string]any) map[string]any {
	args := map[string]any{"id": d.ID, "sheet": strconv.Itoa(d.Sheet)}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

func (b *bench) page(path string) string {
	b.Helper()
	var all string
	for _, lang := range []string{"en", "ja", "zh"} {
		v, err := b.Open(b.T.Context(), plugin.UIRequest{UI: "github", Lang: lang, Viewer: plugin.Viewer{Audience: plugin.ForAdmin}, Route: plugin.Route{Path: path}})
		if err != nil {
			b.Fatalf("%s（%s）：%v", path, lang, err)
		}
		raw, err := json.Marshal(v)
		if err != nil {
			b.Fatal(err)
		}
		all = string(raw)
		if strings.Contains(all, `"type":"failed"`) {
			b.Fatalf("%s（%s）没有打开：%s", path, lang, all)
		}
	}
	return all
}

func (b *bench) command(m plugin.ChatMessage) string {
	b.Helper()
	name, args, _ := strings.Cut(strings.TrimPrefix(m.Text, "/"), " ")
	who := plugin.Scope{SiteID: "s", Room: true, RoomID: room.RoomID, Owner: "room:x", Speaker: m.Sender.ID, Message: &m}
	out, err := b.Command(b.T.Context(), who, name, strings.TrimSpace(args))
	if err != nil {
		b.Fatal(err)
	}
	b.desk.Wait()
	b.track.Wait()
	b.docs.Wait()
	return out.Text
}

func (b *bench) only() *issue.Draft {
	b.Helper()
	list, err := b.desk.All(b.T.Context())
	if err != nil || len(list) != 1 {
		b.Fatalf("应当有一份草稿：%v %v", list, err)
	}
	return &list[0]
}

func (b *bench) press(who, data string, manage bool) string {
	b.Helper()
	d := b.only()
	out, err := b.Press(b.T.Context(), b.room, d.Card, plugin.ChatPerson{ID: "telegram:" + who, Name: who, Manage: manage}, b.button(d, data))
	if err != nil {
		b.Fatal(err)
	}
	b.desk.Wait()
	b.track.Wait()
	b.docs.Wait()
	return out.Toast
}

func (b *bench) button(d *issue.Draft, action string) string {
	if action == "drop" {
		return action + ":" + d.ID
	}
	return action + ":" + d.ID + ":" + strconv.Itoa(d.Material)
}

func picture(t *testing.T) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 40, 30))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// story 是一段典型的反馈：张三三遇到问题，李四四插话，王五五说别的，管理员转达。
func story(t *testing.T) *bench {
	shot := said(2, "张三三", "截图")
	shot.Attachments = []plugin.Attachment{{Ref: "p1", Kind: "image"}, {Ref: "bad", Kind: "file", MIME: "image/heic"}}
	b := setup(t,
		said(1, "张三三", "切换网络后就断开连接，要重启才行，节点 vless://abc@hk.example:443"), shot,
		said(3, "李四四", "我也是，张三三说的一样，Mate 60 上"), said(4, "王五五", "中午吃什么"),
	)
	b.group.files["p1"] = picture(t)
	b.group.files["bad"] = []byte("not an image")
	b.group.model = func(p plugin.HostGenerateParams) string {
		if strings.Contains(p.Prompt, "这样回答") {
			return `{"fields":{"device":"Pura 70 Ultra，HarmonyOS 6.0","version":"0.7.4"}}`
		}
		return "好的：" + `{"relevant":[1,2,3],"reporter":1,"template":"bug_report.yml","title":"[vpn] 切换网络后断开连接，需要重启",
			"fields":{"steps":"1. 连接\n2. 切换网络，张三三那边断开","version":"0.9.9","device":"","terms":"x"}}`
	}
	ask := said(5, "赵六六", "/issue")
	ask.ReplyTo = "1"
	if got := b.command(ask); !strings.Contains(got, "确认卡") {
		t.Fatal(got)
	}
	for _, name := range []string{"张三三", "李四四", "王五五"} {
		b.press(name, "model", false)
	}
	b.press("王五五", "ok", false)
	return b
}

func TestWholeWay(t *testing.T) {
	b := story(t)
	d := b.only()
	if d.State != issue.Open || d.Form.File != "bug_report.yml" || len(d.Lines) != 3 || len(d.Media) != 1 {
		t.Fatalf("%+v", d)
	}
	if raw, _ := json.Marshal(d.Lines); strings.Contains(string(raw), "vless") || strings.Contains(string(raw), "张三三说") {
		t.Errorf("没有遮住：%s", raw)
	}
	for _, p := range b.group.prompts {
		if strings.Contains(p, "vless://") || strings.Contains(p, "张三三") {
			t.Error("没有遮过就给了模型")
		}
	}
	if d.Values["version"] != "" {
		t.Errorf("没人说过的版本号不该填：%q", d.Values["version"])
	}
	if strings.Contains(d.Values["steps"], "张三三") {
		t.Error("名字写进了正文")
	}
	if len(d.Similar) != 1 || d.Similar[0].Number != 7 {
		t.Errorf("查重：%+v", d.Similar)
	}
	card := b.group.sent[0]
	if card.ReplyTo != "1" || !strings.Contains(card.Text, "模型整理不等于同意公开") || !strings.Contains(card.Text, "<@telegram:张三三>") {
		t.Fatalf("%+v", card)
	}
	if !strings.Contains(d.Note, "格式不支持") {
		t.Error(d.Note)
	}

	// 不相干的人点了没有用，本人同意以后才算。
	if got := b.press("旁观者", "ok", false); !strings.Contains(got, "没有用到") {
		t.Error(got)
	}
	if got := b.press("王五五", "drop", false); !strings.Contains(got, "只有") || b.only().State != issue.Open {
		t.Error(got)
	}
	b.press("张三三", "ok", false)
	b.press("李四四", "ok", false)
	if n := len(b.only().Silent()); n != 0 {
		t.Errorf("还有 %d 个人没回答", n)
	}

	// 别人随便回复不接，反馈的人回复才接。
	answer := said(6, "王五五", "0.1")
	answer.ReplyTo = d.Card
	if out, err := b.Message(t.Context(), b.room, answer); err != nil || out.Handled {
		t.Errorf("%v %v", out, err)
	}
	answer = said(7, "张三三", "Pura 70 Ultra，HarmonyOS 6.0，软件是 0.7.4")
	answer.ReplyTo = d.Card
	if out, err := b.Message(t.Context(), b.room, answer); err != nil || !out.Handled {
		t.Fatalf("%v %v", out, err)
	}
	b.desk.Wait()
	b.track.Wait()
	b.docs.Wait()
	b.press("张三三", "model", false)
	b.press("张三三", "ok", false)
	d = b.only()
	if d.Values["version"] != "0.7.4" || len(d.Missing()) != 0 {
		t.Fatalf("没有填上：%v", d.Values)
	}
	if last := b.group.sent[len(b.group.sent)-1]; last.ReplyTo != "7" || !strings.Contains(last.Text, "分别确认") {
		t.Error(last.Text)
	}

	for _, path := range []string{"/", "/settings", "/draft/" + d.ID, "/draft/" + d.ID + "/media/" + d.Media[0].Name} {
		b.page(path)
	}
	if !strings.Contains(b.page("/draft/"+d.ID), "https://t.me/c/1/1") {
		t.Error("没有原消息的链接")
	}

	id, shot := map[string]any{"id": d.ID}, d.Media[0].Name
	b.act("pick", map[string]any{"id": d.ID, "name": d.Media[0].Name, "value": true}, nil)
	b.act("submit", id, map[string]any{"title": "[vpn] 切换网络后断开 someone@example.com", "target": "0", "labels": []any{"bug", "不存在"}, "f:logs": ""})
	d = b.only()
	if d.State != issue.Posted || d.Number == 0 {
		t.Fatalf("%s %s", d.State, d.Note)
	}
	got := b.hub.issues[0]
	for _, want := range []string{"### ArkClash 版本\n\n0.7.4", "### 日志\n\n_No response_", "![](https://github.com/user-attachments/assets/a1)", "LABELS bug"} {
		if !strings.Contains(got.Body, want) {
			t.Errorf("正文里没有 %q：\n%s", want, got.Body)
		}
	}
	if strings.Contains(got.Body, "不存在") || got.Title != "[vpn] 切换网络后断开 [邮箱]" {
		t.Errorf("%s\n%s", got.Title, got.Body)
	}
	if last := b.group.sent[len(b.group.sent)-1]; last.ReplyTo != "1" || !strings.Contains(last.Text, got.URL) {
		t.Error(last.Text)
	}
	if b.desk.Picture(d.ID, shot, true) != nil || len(d.Lines) > 0 {
		t.Error("提交以后图片和原话应当删掉")
	}
	b.page("/draft/" + d.ID)
}

func TestRefusalIsRespected(t *testing.T) {
	b := story(t)
	b.group.model = func(plugin.HostGenerateParams) string {
		return `{"relevant":[1,2],"reporter":1,"template":"bug_report.yml","title":"断开","fields":{"steps":"断开"}}`
	}
	b.press("李四四", "no", false)
	d := b.only()
	if d.State != issue.Open || slices.ContainsFunc(d.Lines, func(l issue.Line) bool { return d.People[l.By].Name == "李四四" }) {
		t.Fatalf("%+v", d.Lines)
	}
	if p := b.group.prompts[len(b.group.prompts)-1]; strings.Contains(p, "Mate 60") {
		t.Error("重新整理时还在用他说的话")
	}
	b.press("张三三", "no", false)
	if d = b.only(); d.State != issue.Dropped {
		t.Error("反馈的人不愿意，应当放弃")
	}
	if len(b.hub.issues) != 2 {
		t.Error("不该提交")
	}
}

func complete(b *bench, extra map[string]any) (string, map[string]any) {
	form := map[string]any{"title": "断开", "f:device": "a", "f:version": "1", "f:steps": "b"}
	for k, v := range extra {
		form[k] = v
	}
	return b.only().ID, form
}

// agree 让还没回答的人都同意。
func (b *bench) agree() {
	b.Helper()
	for _, p := range b.only().Silent() {
		b.press(p.Name, "ok", false)
	}
}

// 有人没回答时不能提交，管理员可以去掉他说的话。
func TestConsentComesFirst(t *testing.T) {
	b := story(t)
	id, form := complete(b, nil)
	submit := func() error {
		_, err := b.request("submit", b.review(b.only(), nil), form)
		return err
	}
	b.press("张三三", "ok", false)
	if err := submit(); err == nil || b.only().State != issue.Open || b.hub.count() != 2 {
		t.Fatalf("李四四还没回答：%v", err)
	}
	if !strings.Contains(b.page("/draft/"+id), "还有 1 个人没同意公开") {
		t.Error("没有说明为什么不能提交")
	}
	b.group.model = func(plugin.HostGenerateParams) string {
		return `{"relevant":[1,2],"reporter":1,"template":"bug_report.yml","title":"断开","fields":{"steps":"断开"}}`
	}
	b.act("without", map[string]any{"id": id, "person": "telegram:李四四"}, nil)
	d := b.only()
	if len(d.Silent()) != 0 || len(d.Lines) != 2 || d.Values["steps"] != "断开" || !strings.Contains(d.Note, "重新整理") {
		t.Fatalf("%+v", d)
	}
	if err := submit(); err != nil || b.only().State != issue.Posted {
		t.Fatal(err, b.only().Note)
	}
}

// 正在处理别的回复时有人不愿意公开，先记下来，他的话不能又放回来。
func TestRefusalWhileBusy(t *testing.T) {
	b := story(t)
	d := b.only()
	first := true
	b.group.model = func(p plugin.HostGenerateParams) string {
		if strings.Contains(p.Prompt, "这样回答") {
			if first {
				first = false
				now, err := b.desk.Get(t.Context(), d.ID)
				if err != nil {
					t.Errorf("读取补充后的确认卡：%v", err)
				}
				out, err := b.Press(t.Context(), b.room, d.Card, plugin.ChatPerson{ID: "telegram:李四四", Name: "李四四"}, b.button(&now, "no"))
				if err != nil || !strings.Contains(out.Toast, "不用你说的话") {
					t.Errorf("%v %v", out, err)
				}
				now, err = b.desk.Get(t.Context(), d.ID)
				if err != nil || slices.ContainsFunc(now.Lines, func(l issue.Line) bool { return now.People[l.By].Name == "李四四" }) || now.Values["steps"] != "" {
					t.Errorf("答应的时候就应当去掉了：%+v %v", now, err)
				}
			}
			return `{"fields":{"device":"Pura 70"}}`
		}
		return `{"relevant":[1,2,3],"reporter":1,"template":"bug_report.yml","title":"断开","fields":{"steps":"重新整理过"}}`
	}
	answer := said(7, "张三三", "Pura 70")
	answer.ReplyTo = d.Card
	if out, err := b.Message(t.Context(), b.room, answer); err != nil || !out.Handled {
		t.Fatalf("%v %v", out, err)
	}
	b.desk.Wait()
	b.press("张三三", "model", false)
	if first {
		t.Fatal("没有走到")
	}
	d = b.only()
	if slices.ContainsFunc(d.Lines, func(l issue.Line) bool { return d.People[l.By].Name == "李四四" }) || d.Values["steps"] != "重新整理过" {
		t.Errorf("%+v", d)
	}
	if !slices.ContainsFunc(d.Lines, func(l issue.Line) bool { return l.ID == "7" }) {
		t.Error("张三三补充的话丢了")
	}
}

func TestSubmitChecks(t *testing.T) {
	b := story(t)
	b.agree()
	d := b.only()
	id := map[string]any{"id": d.ID}
	if out := b.act("submit", id, map[string]any{"title": "x"}); out.Errors["f:version"] == "" || len(b.hub.issues) != 2 {
		t.Errorf("没填完不能提交：%+v", out)
	}
	// GitHub 拒绝时可以改了再提。
	b.hub.refuse = 422
	_, form := complete(b, nil)
	b.act("submit", id, form)
	if d = b.only(); d.State != issue.Open || !strings.Contains(d.Note, "Validation Failed") {
		t.Fatalf("%s %s", d.State, d.Note)
	}
	b.hub.refuse = 0
	// 写进去了但没有回音，再提交时不能有两份。
	b.hub.lose = true
	b.act("submit", id, form)
	if d = b.only(); d.State != issue.Posting || b.hub.count() != 3 {
		t.Fatalf("%s %d", d.State, b.hub.count())
	}
	b.page("/draft/" + d.ID)
	// 后来又来了很多，也要找得到。
	mine := b.hub.issues[0].Number
	for n := range 130 {
		b.hub.issues = append([]gh.Issue{{Number: 100 + n, Title: "别的", Created: start.Add(2 * time.Hour)}}, b.hub.issues...)
	}
	b.act("submit", id, nil)
	if d = b.only(); d.State != issue.Posted || b.hub.count() != 133 || d.Number != mine {
		t.Fatalf("%s %d", d.State, b.hub.count())
	}
}

// 模型没有写标题，又去掉了前面的消息时，用被回复的那句话。
func TestTitleFallsBackToSeed(t *testing.T) {
	b := setup(t, said(1, "李四四", "中午吃什么"), said(2, "王五五", "随便"), said(3, "张三三", "切换网络后断开"))
	b.group.model = func(plugin.HostGenerateParams) string { return `{"relevant":[3],"template":"bug_report.yml"}` }
	ask := said(4, "张三三", "/issue")
	ask.ReplyTo = "3"
	b.command(ask)
	for _, name := range []string{"张三三", "李四四", "王五五"} {
		b.press(name, "model", false)
	}
	if d := b.only(); d.State != issue.Open || !strings.HasSuffix(d.Title, "切换网络后断开") || len(d.Lines) != 1 {
		t.Fatalf("%+v", d)
	}
}

func TestAddToExisting(t *testing.T) {
	b := story(t)
	b.agree()
	id, _ := complete(b, nil)
	b.act("submit", map[string]any{"id": id}, map[string]any{"title": "断开", "target": "7", "f:steps": "步骤"})
	if d := b.only(); d.State != issue.Posted || d.Number != 7 {
		t.Fatalf("%s %s", d.State, d.Note)
	}
	if len(b.hub.written()) != 1 || !strings.HasPrefix(b.hub.written()[0], "7|### 复现步骤与现象\n\n步骤") || strings.Contains(b.hub.written()[0], "No response") {
		t.Errorf("%q", b.hub.written())
	}
}

func TestSecurityIsHeld(t *testing.T) {
	b := setup(t, said(1, "张三三", "改一下请求就能看到别人的配置"))
	b.group.model = func(plugin.HostGenerateParams) string {
		return `{"relevant":[1],"reporter":1,"template":"bug_report.yml","title":"越权","fields":{"steps":"改请求"},"private":true}`
	}
	ask := said(5, "赵六六", "/issue")
	ask.ReplyTo = "1"
	b.command(ask)
	id, form := complete(b, nil)
	b.press("张三三", "model", false)
	_, err := b.request("submit", b.review(b.only(), nil), form)
	if err == nil || len(b.hub.issues) != 2 {
		t.Fatal("安全问题不能直接公开")
	}
	if !strings.Contains(b.page("/draft/"+id), "security/advisories/new") {
		t.Error("没有给出私下报告的地方")
	}
	b.act("public", map[string]any{"id": id}, nil)
	b.agree()
	b.act("submit", map[string]any{"id": id}, form)
	if d := b.only(); d.State != issue.Posted {
		t.Fatal(d.State, d.Note)
	}
}

func TestWithoutModel(t *testing.T) {
	b := setup(t, said(1, "张三三", "一打开就闪退"))
	ask := said(5, "张三三", "/issue")
	ask.ReplyTo = "1"
	b.command(ask)
	b.act("local", map[string]any{"id": b.only().ID}, nil)
	b.agree()
	d := b.only()
	if d.State != issue.Open || d.Values["steps"] != "一打开就闪退" || len(d.Silent()) != 0 || len(b.group.prompts) != 0 {
		t.Fatalf("%+v", d)
	}
}

func TestPeriodAndGates(t *testing.T) {
	b := setup(t, said(1, "张三三", "闪退"), said(2, "张三三", "/other"), said(3, "李四四", "吃饭"))
	b.group.model = func(plugin.HostGenerateParams) string {
		return `{"relevant":[1],"reporter":1,"template":"feature_request.yml","title":"闪退","fields":{"problem":"闪退"}}`
	}
	if got := b.command(said(9, "赵六六", "/issue")); !strings.Contains(got, "回复一条消息") {
		t.Error(got)
	}
	if got := b.command(said(9, "赵六六", "/issue 13:50-14:10")); !strings.Contains(got, "确认卡") {
		t.Fatal(got)
	}
	b.press("张三三", "model", false)
	b.press("李四四", "model", false)
	d := b.only()
	if d.People[d.Reporter].Name != "张三三" || len(d.Lines) != 1 || d.Form.File != "feature_request.yml" {
		t.Fatalf("%+v", d)
	}
	b.act("rules", nil, map[string]any{"who": "managers"})
	if got := b.command(said(9, "赵六六", "/issue 30m")); !strings.Contains(got, "群管理员") {
		t.Error(got)
	}
	b.act("remove", map[string]any{"repo": "o/app"}, nil)
	if got := b.command(said(9, "赵六六", "/issue 30m")); !strings.Contains(got, "还没有选仓库") {
		t.Error(got)
	}
	b.page("/settings")
	b.page("/")
}

func TestPrivateRepositoryNeedsNoConsent(t *testing.T) {
	b := setup(t, said(1, "张三三", "闪退"))
	b.hub.private = true
	if _, err := b.desk.Repo(t.Context(), "o/app", true); err != nil {
		t.Fatal(err)
	}
	ask := said(5, "赵六六", "/issue")
	ask.ReplyTo = "1"
	b.command(ask)
	if d := b.only(); len(d.Silent()) != 0 {
		t.Error("私有仓库不用问")
	}
}
