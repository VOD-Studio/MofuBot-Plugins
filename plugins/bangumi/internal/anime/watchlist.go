package anime

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/internal/feed"
	"github.com/VOD-Studio/mofubot-plugins/plugins/bangumi/internal/personal"
)

const (
	watchLimit = 100
	watchPage  = 10
	watching   = "在追"
	paused     = "暂停"
	finished   = "看完"
	dropped    = "弃番"
)

type watchedShow struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Watched  int    `json:"watched"`
	Episodes int    `json:"episodes,omitempty"`
	Status   string `json:"status"`
}

type watchlist []watchedShow

type tracker struct {
	store personal.Store[watchlist]
}

func (show watchedShow) summary() string {
	progress := fmt.Sprintf("已看 %d 集", show.Watched)
	if show.Episodes > 0 {
		progress = fmt.Sprintf("已看 %d/%d 集", show.Watched, show.Episodes)
	}
	return fmt.Sprintf("%s #%d · %s · %s", show.Title, show.ID, show.Status, progress)
}

func (list watchlist) find(key string) (int, error) {
	match := -1
	for i, show := range list {
		matches := show.Status == watching
		if key != "" {
			matches = strconv.FormatInt(show.ID, 10) == strings.TrimPrefix(key, "#") || !strings.HasPrefix(key, "#") && strings.EqualFold(show.Title, key)
		}
		if !matches {
			continue
		}
		if match >= 0 {
			return -1, errors.New("有多部匹配，请用 /watchlist 查看并指定 #条目ID")
		}
		match = i
	}
	if match < 0 {
		return -1, errors.New("没找到对应追番，请用 /watchlist 查看标题和 #条目ID")
	}
	return match, nil
}

// 同名作品或不同季度不能靠搜索排序替用户选择。
func chooseAnime(key string, matches []subject) (int64, error) {
	if len(matches) == 0 {
		return 0, errors.New("没有找到动画，请换个片名或用 /follow_anime #条目ID")
	}
	var id int64
	for _, item := range matches {
		if strings.EqualFold(item.title(), key) || strings.EqualFold(feed.PlainText(item.Name, 80), key) {
			if id != 0 {
				id = 0
				break
			}
			id = item.ID
		}
	}
	if id != 0 {
		return id, nil
	}
	var choices strings.Builder
	choices.WriteString("请确认要追的动画，发送 /follow_anime #条目ID：")
	for _, item := range matches {
		fmt.Fprintf(&choices, "\n%s · [#%d](<https://bgm.tv/subject/%d>)", item.title(), item.ID, item.ID)
	}
	return 0, errors.New(choices.String())
}

func resolveShow(ctx context.Context, key string) (watchedShow, error) {
	if key == "" || utf8.RuneCountInString(key) > 80 {
		return watchedShow{}, errors.New("请输入番名（最多 80 字）或条目 ID，例如 /follow_anime #400602")
	}
	number, explicit := strings.CutPrefix(key, "#")
	id, err := strconv.ParseInt(number, 10, 64)
	if explicit || err == nil {
		if err != nil || id <= 0 {
			return watchedShow{}, errors.New("条目 ID 必须是正整数，例如 /follow_anime #400602")
		}
	} else {
		matches, err := searchAnime(ctx, key)
		if err != nil {
			return watchedShow{}, err
		}
		id, err = chooseAnime(key, matches)
		if err != nil {
			return watchedShow{}, err
		}
	}
	var detail struct {
		subject
		Kind int `json:"type"`
		Eps  int `json:"eps"`
	}
	if err := fetchBangumiJSON(ctx, fmt.Sprintf("%s/v0/subjects/%d", bangumiAPI, id), &detail, errors.New("无法读取 Bangumi 条目，请检查 ID 或稍后再试")); err != nil {
		return watchedShow{}, err
	}
	if detail.ID != id || detail.Kind != 2 || detail.title() == "" {
		return watchedShow{}, errors.New("该条目不是可追的动画，请用 /bangumi_search 查找动画条目")
	}
	// eps 是正片集数，total_episodes 还包含特典等内容。
	return watchedShow{ID: id, Title: detail.title(), Episodes: max(0, detail.Eps), Status: watching}, nil
}

func (t *tracker) add(ctx context.Context, key string, scope plugin.Scope) (plugin.Result, error) {
	list, err := t.store.Load(scope)
	if err != nil {
		return plugin.Result{}, err
	}
	if strings.HasPrefix(key, "#") {
		if i, err := list.find(key); err == nil {
			return plugin.Result{Text: "已在追番列表：" + list[i].summary()}, nil
		}
	}
	show, err := resolveShow(ctx, key)
	if err != nil {
		return plugin.Result{}, err
	}
	var reply string
	err = t.store.Update(scope, func(list *watchlist) error {
		for _, current := range *list {
			if current.ID == show.ID {
				reply = "已在追番列表：" + current.summary()
				return nil
			}
		}
		if len(*list) >= watchLimit {
			return fmt.Errorf("最多保存 %d 部，请先用 /watch_remove #条目ID 移除旧记录", watchLimit)
		}
		*list = append(*list, show)
		reply = fmt.Sprintf("已加入追番：%s\n看完一集后发 /watch_progress #%d 1，或用 /watch_calendar 查看本周安排。", show.summary(), show.ID)
		return nil
	})
	if err != nil {
		return plugin.Result{}, err
	}
	return plugin.Result{Text: reply}, nil
}

func (t *tracker) change(scope plugin.Scope, action, key string, episode *int) (plugin.Result, error) {
	key = strings.TrimSpace(key)
	if key == "" && action != "progress" {
		return plugin.Result{}, errors.New("请指定追番标题或 #条目ID")
	}
	var reply string
	err := t.store.Update(scope, func(list *watchlist) error {
		i, err := list.find(key)
		if err != nil {
			return err
		}
		show := &(*list)[i]
		switch action {
		case "progress":
			if episode == nil || *episode < 0 || *episode > 99999 {
				return errors.New("请填写已看的正片集数（0–99999）")
			}
			if show.Episodes > 0 && *episode > show.Episodes {
				return fmt.Errorf("这部番登记了 %d 集正片，请检查进度", show.Episodes)
			}
			show.Watched, show.Status = *episode, watching
			if show.Episodes > 0 && show.Watched == show.Episodes {
				show.Status = finished
			}
		case "pause":
			show.Status = paused
		case "resume":
			show.Status = watching
		case "finish":
			show.Status = finished
			if show.Episodes > 0 {
				show.Watched = show.Episodes
			}
		case "drop":
			show.Status = dropped
		case "remove":
			reply = "已删除追番记录：" + show.Title
			*list = slices.Delete(*list, i, i+1)
			return nil
		default:
			return errors.New("不支持的追番操作")
		}
		reply = show.summary()
		return nil
	})
	if err != nil {
		return plugin.Result{}, err
	}
	return plugin.Result{Text: reply}, nil
}
