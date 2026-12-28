package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/plugintest"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/docs"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/follow"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
)

type followTransport func(*http.Request) (*http.Response, error)

func (f followTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type followFixture struct {
	*bench
	store    *plugin.Host
	storeDir string
	lookups  int
	member   func(plugin.ChatPeopleParams) ([]plugin.ChatPerson, error)
	send     func(plugin.ChatSendParams) error
	req      func(*http.Request) error
}

var followDrafts = plugin.Collection[issue.Draft]{Scope: plugin.PerPlugin, Name: "drafts"}

func followFixtureFor(t *testing.T, people ...string) *followFixture {
	t.Helper()
	b := &bench{T: t, hub: newHub(t), group: &group{}, now: start}
	f := &followFixture{bench: b, storeDir: t.TempDir()}
	client := gh.New("token")
	client.API = b.hub.URL
	client.HTTP.Transport = followTransport(func(r *http.Request) (*http.Response, error) {
		f.lookups++
		if f.req != nil {
			if err := f.req(r); err != nil {
				return nil, err
			}
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	f.start(client)
	if err := b.desk.Change(t.Context(), func(set *issue.Settings) error {
		set.Repos = []string{"o/app"}
		set.Rooms = map[string][]string{issue.Key(room): {"o/app"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	b.hub.issues = nil
	b.hub.talk = map[string][]gh.Issue{}
	for i, person := range people {
		number := i + 7
		id := strconv.Itoa(number)
		d := issue.Draft{
			ID: id, Number: number, State: issue.Posted, Repo: "o/app", Room: room, Seed: "1", Title: "无法连接", Updated: b.now,
			People: []issue.Party{{ID: person}},
		}
		if err := followDrafts.Put(t.Context(), f.store, id, d); err != nil {
			t.Fatal(err)
		}
		at := b.now.Add(time.Minute)
		b.hub.issues = append(b.hub.issues, gh.Issue{Number: number, State: "open", Updated: at, Comments: 1})
		b.hub.talk[id] = []gh.Issue{{Created: at, User: gh.User{Login: "maintainer"}, Body: "进展 " + id}}
	}
	b.now = b.now.Add(10 * time.Minute)
	return f
}

func (f *followFixture) start(client *gh.Client) {
	f.Helper()
	b := f.bench
	b.desk, b.track = &issue.Desk{GitHub: client, Now: func() time.Time { return b.now }}, &follow.Follow{}
	b.docs = &docs.Library{}
	p := newPlugin(b.desk, b.track, b.docs)
	init := p.Init
	p.Init = func(ctx context.Context, h *plugin.Host, p plugin.InitializeParams) error {
		f.store = h
		return init(ctx, h, p)
	}
	b.Session = plugintest.Start(f.T, p, plugintest.Options{StoreDir: f.storeDir, Host: func(ctx context.Context, method string, raw json.RawMessage) (any, error) {
		switch method {
		case plugin.MethodHostChatPeople:
			var p plugin.ChatPeopleParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			if f.member != nil {
				return f.member(p)
			}
			return []plugin.ChatPerson{{ID: p.ID}}, nil
		case plugin.MethodHostChatSend:
			var p plugin.ChatSendParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			if f.send != nil {
				if err := f.send(p); err != nil {
					return nil, err
				}
			}
		}
		return b.group.host(ctx, method, raw)
	}})
}

func (f *followFixture) unbind() error {
	return f.desk.Change(f.T.Context(), func(set *issue.Settings) error {
		delete(set.Rooms, issue.Key(room))
		return nil
	})
}

func (f *followFixture) fire() error {
	return f.FireSchedule(f.T.Context(), plugin.ScheduleFireParams{ID: follow.ScheduleID})
}

func TestUnboundRepositoryIsNotPolled(t *testing.T) {
	f := followFixtureFor(t, "telegram:1")
	if err := f.unbind(); err != nil {
		t.Fatal(err)
	}
	if got := f.check(); len(got) != 0 || f.lookups != 0 {
		t.Fatalf("解绑后仍有投递或 GitHub 请求：%+v，%d 次请求", got, f.lookups)
	}
}

func TestFollowRechecksCurrentAuthorization(t *testing.T) {
	t.Run("解绑发生在查群成员时", func(t *testing.T) {
		f := followFixtureFor(t, "telegram:1")
		f.member = func(p plugin.ChatPeopleParams) ([]plugin.ChatPerson, error) {
			return []plugin.ChatPerson{{ID: p.ID}}, f.unbind()
		}
		if got := f.check(); len(got) != 0 {
			t.Fatalf("解绑后仍收到私信：%+v", got)
		}
	})
	t.Run("反馈人已经离开原群", func(t *testing.T) {
		f := followFixtureFor(t, "telegram:1")
		f.member = func(plugin.ChatPeopleParams) ([]plugin.ChatPerson, error) { return nil, nil }
		if got := f.check(); len(got) != 0 {
			t.Fatalf("退群后仍收到私信：%+v", got)
		}
	})
	t.Run("反馈人已经不同", func(t *testing.T) {
		f := followFixtureFor(t, "telegram:1")
		f.member = func(p plugin.ChatPeopleParams) ([]plugin.ChatPerson, error) {
			err := followDrafts.Update(t.Context(), f.store, "7", func(d *issue.Draft) error {
				d.People[0].ID = "telegram:2"
				return nil
			})
			return []plugin.ChatPerson{{ID: p.ID}}, err
		}
		if got := f.check(); len(got) != 0 {
			t.Fatalf("发给了过期的接收人：%+v", got)
		}
	})
	t.Run("私信被拒时刚解绑", func(t *testing.T) {
		f := followFixtureFor(t, "telegram:1")
		f.send = func(p plugin.ChatSendParams) error {
			if p.Person == "" {
				return nil
			}
			if err := f.unbind(); err != nil {
				return err
			}
			return errShy
		}
		if got := f.check(); len(got) != 0 {
			t.Fatalf("解绑后发到了原群：%+v", got)
		}
	})
}

func TestPrivateFollowDoesNotFallBack(t *testing.T) {
	for _, initiallyPrivate := range []bool{true, false} {
		t.Run(strconv.FormatBool(initiallyPrivate), func(t *testing.T) {
			f := followFixtureFor(t, "telegram:1")
			f.hub.private = initiallyPrivate
			var attempts int
			f.send = func(p plugin.ChatSendParams) error {
				if p.Person == "" {
					return nil
				}
				if attempts == 0 {
					f.hub.private = true // 也覆盖私聊尝试期间从公开改成私有。
				}
				attempts++
				return errShy
			}
			if err := f.fire(); err == nil || len(f.group.sent) != 0 || attempts != 1 {
				t.Fatalf("私信失败应待重试，不能发到群：%v，%+v，%d 次私信", err, f.group.sent, attempts)
			}
			f.hub.private = false // 已经按私有内容登记，公开后也不回退。
			if err := f.fire(); err == nil || len(f.group.sent) != 0 || attempts != 2 {
				t.Fatalf("私有内容被发到群或没重试：%v，%+v，%d 次私信", err, f.group.sent, attempts)
			}
			f.send = nil
			if got := f.check(); len(got) != 1 || got[0].Person != "telegram:1" || !strings.Contains(got[0].Text, "进展 7") {
				t.Fatalf("没有补投私信：%+v", got)
			}
		})
	}
}

func TestFollowRetriesOnlyFailedDelivery(t *testing.T) {
	f := followFixtureFor(t, "telegram:1", "telegram:2")
	f.send = func(p plugin.ChatSendParams) error {
		if p.Person == "telegram:2" {
			return errors.New("聊天平台暂时断线")
		}
		return nil
	}
	if err := f.fire(); err == nil || len(f.group.sent) != 1 || f.group.sent[0].Person != "telegram:1" {
		t.Fatalf("失败不该拦住另一位反馈人：%v，%+v", err, f.group.sent)
	}
	f.hub.talk["8"] = nil // 上一次已经看到的进展不能因重试时 GitHub 内容变化而消失。
	f.send = nil
	f.start(f.desk.GitHub)
	if got := f.check(); len(got) != 1 || got[0].Person != "telegram:2" || !strings.Contains(got[0].Text, "进展 8") {
		t.Fatalf("只应补投原来失败的消息：%+v", got)
	}
	if got := f.check(); len(got) != 0 {
		t.Fatalf("成功后再次投递：%+v", got)
	}
}

func TestPrivateFollowRechecksGitHubIssueAccess(t *testing.T) {
	f := followFixtureFor(t, "telegram:1")
	f.hub.private = true
	f.req = func(r *http.Request) error {
		if r.URL.Path == "/repos/o/app/issues/7" {
			return errors.New("令牌不再有 Issue 权限")
		}
		return nil
	}
	if err := f.fire(); err == nil || len(f.group.sent) != 0 {
		t.Fatalf("不能仅凭仓库元数据就投递私有进展：%v，%+v", err, f.group.sent)
	}
	f.req = nil
	if got := f.check(); len(got) != 1 || got[0].Person != "telegram:1" {
		t.Fatalf("恢复 Issue 权限后没有补投：%+v", got)
	}
}

func TestFollowRetriesUnavailableMembership(t *testing.T) {
	f := followFixtureFor(t, "telegram:1")
	f.member = func(plugin.ChatPeopleParams) ([]plugin.ChatPerson, error) {
		return nil, errors.New("暂时查不到群成员")
	}
	if err := f.fire(); err == nil || len(f.group.sent) != 0 {
		t.Fatalf("身份未核实时不能投递：%v，%+v", err, f.group.sent)
	}
	f.member = nil
	if got := f.check(); len(got) != 1 || got[0].Person != "telegram:1" {
		t.Fatalf("恢复查询后没有补投：%+v", got)
	}
}
