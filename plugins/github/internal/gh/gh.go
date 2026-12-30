// Package gh 调用 GitHub 的接口，只连 github.com。
package gh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/form"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/redact"
)

var repoName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9._-]{1,100}$`)

// Name 检查并整理仓库的写法，也接受网址。
func Name(s string) (string, bool) {
	s = strings.TrimSpace(s)
	for _, p := range []string{"https://", "http://", "www.", "github.com/"} {
		s = strings.TrimPrefix(s, p)
	}
	s = strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git")
	return s, repoName.MatchString(s) && !strings.HasSuffix(s, "/.") && !strings.HasSuffix(s, "/..")
}

// 出错的原因，界面按它说明怎么办。
var (
	ErrToken   = errors.New("令牌无效或已过期")
	ErrAccess  = errors.New("找不到仓库，或令牌没有权限")
	ErrLimit   = errors.New("GitHub 限制了请求次数，请稍后再试")
	ErrOffline = errors.New("暂时连不上 GitHub")
)

// Error 是 GitHub 拒绝请求时给的说明。
type Error struct {
	Status  int
	Message string
	reason  error
}

func (e *Error) Error() string {
	if e.reason != nil {
		return e.reason.Error()
	}
	return fmt.Sprintf("GitHub 返回 %d：%s", e.Status, e.Message)
}

func (e *Error) Unwrap() error { return e.reason }

// Refused 表示 GitHub 收到了请求并且拒绝了，可以确定没有写进去。
func Refused(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status >= 400 && e.Status < 500
}

// Client 用一个令牌访问 GitHub。令牌为空时只能读公开仓库。
type Client struct {
	Token string
	// API、Uploads 和 Raw 只在测试里改。
	API, Uploads, Raw string
	HTTP              *http.Client
}

// New 返回连接 github.com 的 Client。
func New(token string) *Client {
	return &Client{
		Token: strings.TrimSpace(token), API: "https://api.github.com", Uploads: "https://uploads.github.com",
		Raw: "https://raw.githubusercontent.com",
		HTTP: &http.Client{
			Timeout: 3 * time.Minute, // 上传视频比较慢，其他请求由 ctx 限制
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				// 仓库改名后会跳转，但令牌不能带去别的地方。
				if len(via) > 3 || req.URL.Host != via[0].URL.Host || req.URL.Scheme != via[0].URL.Scheme {
					return errors.New("GitHub 跳转到了别的地址")
				}
				return nil
			},
		},
	}
}

func (c *Client) do(ctx context.Context, method, address string, body []byte, kind string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "MofuBot-Plugins (github)")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", kind)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w：%s", ErrOffline, reason(err))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return ErrOffline
	}
	if resp.StatusCode >= 300 {
		return refusal(resp, raw)
	}
	if out == nil {
		return nil
	}
	if json.Unmarshal(raw, out) != nil {
		return errors.New("GitHub 返回的内容看不懂")
	}
	return nil
}

// reason 去掉错误里的网址，上传的网址带着文件名。
func reason(err error) string {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err.Error()
	}
	return err.Error()
}

func refusal(resp *http.Response, raw []byte) error {
	var v struct {
		Message string
		Errors  []json.RawMessage
	}
	_ = json.Unmarshal(raw, &v)
	e := &Error{Status: resp.StatusCode, Message: v.Message}
	for _, one := range v.Errors {
		var d struct{ Message, Field, Code string }
		if json.Unmarshal(one, &d) == nil && (d.Message != "" || d.Field != "") {
			e.Message += "；" + strings.TrimSpace(d.Message+" "+d.Field+" "+d.Code)
		}
	}
	limited := resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "" || strings.Contains(strings.ToLower(v.Message), "rate limit")
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		e.reason = ErrToken
	case resp.StatusCode == http.StatusTooManyRequests, resp.StatusCode == http.StatusForbidden && limited:
		e.reason = ErrLimit
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusForbidden:
		e.reason = ErrAccess
	}
	return e
}

func (c *Client) get(ctx context.Context, address string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return c.do(ctx, http.MethodGet, c.API+address, nil, "", out)
}

func (c *Client) post(ctx context.Context, address string, in, out any) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return c.do(ctx, http.MethodPost, c.API+address, raw, "application/json", out)
}

// Repo 是一个仓库的情况。
type Repo struct {
	ID        int64  `json:"id"`
	Name      string `json:"full_name"`
	Private   bool   `json:"private"`
	Archived  bool   `json:"archived"`
	HasIssues bool   `json:"has_issues"`
	HasWiki   bool   `json:"has_wiki"`
	// Branch 是默认分支。
	Branch string `json:"default_branch"`
	// Permissions 没有令牌时为空。上传图片要 Push，贴标签也要。
	Permissions struct {
		Push   bool `json:"push"`
		Triage bool `json:"triage"`
	} `json:"permissions"`
}

// Repo 读取仓库的情况。
func (c *Client) Repo(ctx context.Context, repo string) (r Repo, err error) {
	return r, c.get(ctx, "/repos/"+repo, &r)
}

// Templates 读取仓库的 issue 模板，仓库自己没有时用组织 .github 仓库里的。Set 里可能没有模板。
func (c *Client) Templates(ctx context.Context, repo string) (form.Set, error) {
	owner, _, _ := strings.Cut(repo, "/")
	for _, from := range []string{repo, owner + "/.github"} {
		set, err := c.templates(ctx, from)
		if !errors.Is(err, ErrAccess) {
			return set, err
		}
	}
	return form.Set{}, nil
}

func (c *Client) templates(ctx context.Context, repo string) (set form.Set, err error) {
	const dir = "/contents/.github/ISSUE_TEMPLATE"
	var files []struct {
		Name string `json:"name"`
		Type string `json:"type"`
		Size int    `json:"size"`
	}
	if err := c.get(ctx, "/repos/"+repo+dir, &files); err != nil {
		return set, err
	}
	var bad error
	for _, f := range files {
		ext := strings.ToLower(path.Ext(f.Name))
		if f.Type != "file" || f.Size > 256<<10 || (ext != ".yml" && ext != ".yaml" && ext != ".md") || len(set.Templates) >= 20 {
			continue
		}
		var one struct {
			Content []byte `json:"content"`
		}
		if err := c.get(ctx, "/repos/"+repo+dir+"/"+url.PathEscape(f.Name), &one); err != nil {
			return set, err
		}
		if strings.TrimSuffix(strings.ToLower(f.Name), ext) == "config" {
			set.Links, _ = form.ParseConfig(one.Content)
			continue
		}
		t, err := form.Parse(f.Name, one.Content)
		if err != nil {
			bad = err // 一个写坏了不影响别的
			continue
		}
		set.Templates = append(set.Templates, t)
	}
	if len(set.Templates) == 0 {
		return set, bad
	}
	return set, nil
}

// Labels 列出仓库里有的标签，最多 200 个。
func (c *Client) Labels(ctx context.Context, repo string) ([]string, error) {
	var out []string
	for page := 1; page <= 2; page++ {
		var list []struct{ Name string }
		if err := c.get(ctx, fmt.Sprintf("/repos/%s/labels?per_page=100&page=%d", repo, page), &list); err != nil {
			return nil, err
		}
		for _, v := range list {
			out = append(out, v.Name)
		}
		if len(list) < 100 {
			break
		}
	}
	return out, nil
}

// Issue 是一个 issue。
type Issue struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
	URL    string `json:"html_url"`
	Body   string `json:"body"`
	// Reason 是关闭的原因：completed、not_planned 或 duplicate。
	Reason   string    `json:"state_reason"`
	Comments int       `json:"comments"`
	Created  time.Time `json:"created_at"`
	Updated  time.Time `json:"updated_at"`
	Closed   time.Time `json:"closed_at"`
	Labels   []struct {
		Name string `json:"name"`
	} `json:"labels"`
	User User `json:"user"`
	// Pull 不为空时其实是 PR。
	Pull *struct{} `json:"pull_request"`
}

// User 是 GitHub 上的一个账号，Type 是 User、Bot 或 Organization。
type User struct {
	Login string `json:"login"`
	Type  string `json:"type"`
}

// Recent 列出最近新建的 issue，新的在前。
func (c *Client) Recent(ctx context.Context, repo string, n int) ([]Issue, error) {
	var list []Issue
	if err := c.get(ctx, fmt.Sprintf("/repos/%s/issues?state=all&sort=created&direction=desc&per_page=%d", repo, n), &list); err != nil {
		return nil, err
	}
	out := list[:0]
	for _, v := range list {
		if v.Pull == nil {
			out = append(out, v)
		}
	}
	return out, nil
}

// Newest 列出 after 以后新建的 issue 和 PR，新的在前，最多 1000 个。more 表示没有列完。
func (c *Client) Newest(ctx context.Context, repo string, after time.Time) (out []Issue, more bool, err error) {
	for page := 1; page <= 10; page++ {
		var list []Issue
		if err := c.get(ctx, fmt.Sprintf("/repos/%s/issues?state=all&sort=created&direction=desc&per_page=100&page=%d", repo, page), &list); err != nil {
			return nil, false, err
		}
		for _, v := range list {
			if !v.Created.After(after) {
				return out, false, nil
			}
			out = append(out, v)
		}
		if len(list) < 100 {
			return out, false, nil
		}
	}
	return out, true, nil
}

// Search 在标题里找 issue，text 里空格分开的词都要有。每个词加上引号，不能带进别的搜索条件。
func (c *Client) Search(ctx context.Context, repo, text string) ([]Issue, error) {
	terms := strings.Fields(strings.NewReplacer(`"`, " ", `\`, " ").Replace(text))
	if len(terms) == 0 {
		return nil, nil
	}
	q := url.Values{"q": {`repo:` + repo + ` is:issue in:title "` + strings.Join(terms, `" "`) + `"`}, "per_page": {"20"}}
	var out struct{ Items []Issue }
	err := c.get(ctx, "/search/issues?"+q.Encode(), &out)
	return out.Items, err
}

// Get 读取一个 issue，是 PR 时返回错误。
func (c *Client) Get(ctx context.Context, repo string, number int) (v Issue, err error) {
	if err := c.get(ctx, fmt.Sprintf("/repos/%s/issues/%d", repo, number), &v); err != nil {
		return v, err
	}
	if v.Pull != nil {
		return v, fmt.Errorf("#%d 是 PR，不是 issue", number)
	}
	return v, nil
}

// Listed 按条件列出 issue，新的在前。more 表示还有下一页，因为 GitHub 把 PR 也混在里面，一页可能不满。
func (c *Client) Listed(ctx context.Context, repo, state string, page, size int) (out []Issue, more bool, err error) {
	var list []Issue
	if err := c.get(ctx, fmt.Sprintf("/repos/%s/issues?state=%s&sort=created&direction=desc&per_page=%d&page=%d", repo, state, size, page), &list); err != nil {
		return nil, false, err
	}
	return slices.DeleteFunc(list, func(v Issue) bool { return v.Pull != nil }), len(list) == size, nil
}

// Changed 列出 since 之后有变化的 issue 和 PR，旧的在前，一次最多 300 个。more 表示后面还有。
func (c *Client) Changed(ctx context.Context, repo string, since time.Time) (out []Issue, more bool, err error) {
	for page := 1; page <= 3; page++ {
		var list []Issue
		if err := c.get(ctx, fmt.Sprintf("/repos/%s/issues?state=all&sort=updated&direction=asc&per_page=100&page=%d&since=%s", repo, page, url.QueryEscape(since.UTC().Format(time.RFC3339))), &list); err != nil {
			return nil, false, err
		}
		out = append(out, list...)
		if len(list) < 100 {
			return out, false, nil
		}
	}
	return out, true, nil
}

// SetState 关闭或重新打开一个 issue。reason 只在关闭时用，completed 或 not_planned。
func (c *Client) SetState(ctx context.Context, repo string, number int, state, reason string) (v Issue, err error) {
	in := map[string]string{"state": state}
	if state == "closed" {
		in["state_reason"] = reason
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return v, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return v, c.do(ctx, http.MethodPatch, fmt.Sprintf("%s/repos/%s/issues/%d", c.API, repo, number), raw, "application/json", &v)
}

// ReleaseAsset 是发布版本附带的一个可下载文件。
type ReleaseAsset struct {
	Name  string `json:"name"`
	State string `json:"state"`
	URL   string `json:"browser_download_url"`
}

// Release 是一个发布的版本。
type Release struct {
	Tag        string         `json:"tag_name"`
	Name       string         `json:"name"`
	Body       string         `json:"body"`
	URL        string         `json:"html_url"`
	Draft      bool           `json:"draft"`
	Prerelease bool           `json:"prerelease"`
	Published  time.Time      `json:"published_at"`
	Assets     []ReleaseAsset `json:"assets"`
}

var fourPartVersion = regexp.MustCompile(`^[vV]?[0-9]+(?:\.[0-9]+){3}$`)

// ForChat 保留完整的四段版本号。网址也包含标签，命中隐私规则时改发仓库的发布列表。
func (r Release) ForChat(repo string) (tag, link string) {
	if !fourPartVersion.MatchString(r.Tag) && redact.Text(r.Tag) != r.Tag {
		return "［已隐藏标签］", "https://github.com/" + repo + "/releases"
	}
	return r.Tag, r.URL
}

// Releases 列出最近发布的版本，新的在前，不含草稿。
func (c *Client) Releases(ctx context.Context, repo string) ([]Release, error) {
	var out []Release
	err := c.get(ctx, "/repos/"+repo+"/releases?per_page=100", &out)
	return slices.DeleteFunc(out, func(r Release) bool { return r.Draft || r.Published.IsZero() }), err
}

// Run 是一次 Actions 运行。
type Run struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	Title      string    `json:"display_title"`
	URL        string    `json:"html_url"`
	Event      string    `json:"event"`
	Conclusion string    `json:"conclusion"`
	Updated    time.Time `json:"updated_at"`
}

// Failed 表示没有通过。取消和跳过的既不算通过，也不算失败。
func (r Run) Failed() bool {
	return r.Conclusion == "failure" || r.Conclusion == "timed_out" || r.Conclusion == "startup_failure"
}

// Runs 列出一个分支上 since 以后开始、已经结束的运行，新的在前。无法读取时返回错误。
func (c *Client) Runs(ctx context.Context, repo, branch string, since time.Time) ([]Run, error) {
	var all []Run
	q := url.Values{"branch": {branch}, "status": {"completed"}, "created": {">=" + since.UTC().Format(time.RFC3339)}, "per_page": {"100"}, "exclude_pull_requests": {"true"}}
	for page := 1; page <= 10; page++ { // 带条件时 GitHub 最多给 1000 个
		var out struct {
			Runs []Run `json:"workflow_runs"`
		}
		q.Set("page", strconv.Itoa(page))
		if err := c.get(ctx, "/repos/"+repo+"/actions/runs?"+q.Encode(), &out); err != nil {
			return nil, err
		}
		if all = append(all, out.Runs...); len(out.Runs) < 100 {
			break
		}
	}
	// 复刻仓库里同名的分支也会列出来，只要推送、定时和手动触发的。
	return slices.DeleteFunc(all, func(r Run) bool { return strings.HasPrefix(r.Event, "pull_request") }), nil
}

// Count 按 GitHub 的搜索条件数 issue 和 PR，并返回最前面的几个。
func (c *Client) Count(ctx context.Context, repo, filter string) (total int, list []Issue, err error) {
	var out struct {
		Total int `json:"total_count"`
		Items []Issue
	}
	q := url.Values{"q": {"repo:" + repo + " " + filter}, "per_page": {"5"}}
	err = c.get(ctx, "/search/issues?"+q.Encode(), &out)
	return out.Total, out.Items, err
}

// File 是仓库里的一个文件，SHA 不变时内容也不变。
type File struct {
	Path string `json:"path"`
	Type string `json:"type"`
	SHA  string `json:"sha"`
	Size int64  `json:"size"`
}

// Files 列出一个分支上的全部文件。仓库特别大时 GitHub 只给一部分。
func (c *Client) Files(ctx context.Context, repo, branch string) ([]File, error) {
	var out struct{ Tree []File }
	err := c.get(ctx, "/repos/"+repo+"/git/trees/"+url.PathEscape(branch)+"?recursive=1", &out)
	return slices.DeleteFunc(out.Tree, func(f File) bool { return f.Type != "blob" }), err
}

// Blob 读一个文件的内容。
func (c *Client) Blob(ctx context.Context, repo, sha string) ([]byte, error) {
	var out struct{ Content []byte }
	return out.Content, c.get(ctx, "/repos/"+repo+"/git/blobs/"+sha, &out)
}

// WikiPage 读公开仓库 Wiki 的一页，没有时返回空。GitHub 没有给 Wiki 的接口，这里取它公开的原文，不带令牌。
func (c *Client) WikiPage(ctx context.Context, repo, page string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Raw+"/wiki/"+repo+"/"+url.PathEscape(page)+".md", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "MofuBot-Plugins (github)")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w：%s", ErrOffline, reason(err))
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return "", nil
	case resp.StatusCode == http.StatusTooManyRequests:
		return "", ErrLimit
	case resp.StatusCode != http.StatusOK:
		return "", ErrOffline
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return "", ErrOffline
	}
	return string(raw), nil
}

// Me 返回令牌是哪个账号的。
func (c *Client) Me(ctx context.Context) (u User, err error) { return u, c.get(ctx, "/user", &u) }

// NewIssue 是要新建的 issue。
type NewIssue struct {
	Title     string   `json:"title"`
	Body      string   `json:"body"`
	Labels    []string `json:"labels,omitempty"`
	Assignees []string `json:"assignees,omitempty"`
	Type      string   `json:"type,omitempty"`
}

// Create 新建一个 issue。
func (c *Client) Create(ctx context.Context, repo string, in NewIssue) (v Issue, err error) {
	return v, c.post(ctx, "/repos/"+repo+"/issues", in, &v)
}

// Comment 在一个 issue 下面回复，返回评论的网址。
func (c *Client) Comment(ctx context.Context, repo string, number int, body string) (string, error) {
	var v struct {
		URL string `json:"html_url"`
	}
	err := c.post(ctx, fmt.Sprintf("/repos/%s/issues/%d/comments", repo, number), map[string]string{"body": body}, &v)
	return v.URL, err
}

// Comments 列出一个 issue 在 since 之后的评论。
func (c *Client) Comments(ctx context.Context, repo string, number int, since time.Time) ([]Issue, error) {
	var out []Issue
	for page := 1; ; page++ {
		var list []Issue
		if err := c.get(ctx, fmt.Sprintf("/repos/%s/issues/%d/comments?per_page=100&page=%d&since=%s", repo, number, page, url.QueryEscape(since.UTC().Format(time.RFC3339))), &list); err != nil {
			return nil, err
		}
		if out = append(out, list...); len(list) < 100 {
			return out, nil
		}
	}
}

// Upload 上传一张图片或一段视频，返回可以写进正文的网址。传上去就不能删除。
//
// 用的是 gh 命令行 --attach 的同一个接口，GitHub 没有为它写文档。令牌要能写这个仓库，
// GitHub App 的安装令牌不行。
func (c *Client) Upload(ctx context.Context, repo int64, name, mime string, data []byte) (string, error) {
	q := url.Values{"name": {name}, "content_type": {mime}, "repository_id": {strconv.FormatInt(repo, 10)}}
	var v struct {
		URL string `json:"url"`
	}
	err := c.do(ctx, http.MethodPost, c.Uploads+"/user-attachments/assets?"+q.Encode(), data, "application/octet-stream", &v)
	if err != nil {
		return "", err
	}
	if u, err := url.Parse(v.URL); err != nil || u.Scheme != "https" || strings.ContainsAny(v.URL, " \n<>()") {
		return "", errors.New("GitHub 没有返回附件的网址")
	}
	return v.URL, nil
}
