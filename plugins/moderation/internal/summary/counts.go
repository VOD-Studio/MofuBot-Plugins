package summary

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/present"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/storage"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

const SourceAutomatic = "automatic"

func Source(kind string) string {
	switch kind {
	case record.KindExternal, record.KindReport, record.KindManual:
		return kind
	default:
		return SourceAutomatic
	}
}

type Counts struct {
	Handled, Trial, external, failed, untouched int
	automatic, manual, reports                  int
	Waiting, Pending, submitted                 int
	corrected, denied                           int
}

func Yesterday(now time.Time) (from, to time.Time) {
	y, m, d := now.UTC().Date()
	to = time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	return to.AddDate(0, 0, -1), to
}

func (s *Counts) Add(c record.Case, from, to int64) {
	if c.AppealState == record.AppealPending {
		s.Pending++
	}
	if c.AppealAt >= from && c.AppealAt < to {
		s.submitted++
	}
	if c.AppealReviewedAt >= from && c.AppealReviewedAt < to {
		switch {
		case c.AppealState == record.AppealAccepted && c.Misjudged:
			s.corrected++
		case c.AppealState == record.AppealRejected:
			s.denied++
		}
	}
	if c.State == record.Waiting {
		s.Waiting++
	}
	if c.At < from || c.At >= to {
		return
	}
	switch Source(c.Kind) {
	case record.KindExternal:
		s.external++
		return
	case record.KindReport:
		s.reports++
	case record.KindManual:
		s.manual++
	default:
		s.automatic++
	}
	switch c.State {
	case record.Done, record.Expired, record.Undone:
		s.Handled++
	case record.Trial:
		s.Trial++
	case record.Failed:
		s.failed++
	default:
		s.untouched++
	}
}

func Summarize(ctx context.Context, host *plugin.Host, group telegram.Group, from, to time.Time) (s Counts, err error) {
	err = storage.Each(ctx, host, record.Cases, "", func(e plugin.Entry[record.Case]) bool {
		if group == (telegram.Group{}) || e.Value.Group == group {
			s.Add(e.Value, from.Unix(), to.Unix())
		}
		return true
	})
	return s, err
}

type Metric struct {
	Label string
	Value int
}

func (s Counts) Metrics(l present.Language) []Metric {
	return []Metric{
		{l.Say("已执行（含到期或撤销）", "Applied (including expired or undone)", "実行済み（期限切れ・取消含む）"), s.Handled},
		{l.Say("试运行", "Trial only", "試運転のみ"), s.Trial},
		{l.Say("执行失败", "Failed", "実行失敗"), s.failed},
		{l.Say("未执行（含待办或忽略）", "Not applied (including pending or ignored)", "未実行（確認待ち・無視を含む）"), s.untouched},
		{l.Say("群内其他管理员操作", "External Telegram moderation", "Telegram での外部管理操作"), s.external},
		{l.Say("自动规则记录", "Automatic rule cases", "自動ルールの記録"), s.automatic},
		{l.Say("人工管理记录", "Manual moderation cases", "手動管理の記録"), s.manual},
		{l.Say("成员举报记录", "Member report cases", "メンバーの通報記録"), s.reports},
		{l.Say("新增申诉", "New appeals", "新規の申立て"), s.submitted},
		{l.Say("确认误判", "Confirmed false positives", "確認された誤判定"), s.corrected},
		{l.Say("申诉驳回", "Appeals denied", "却下した申立て"), s.denied},
	}
}

func (s Counts) Lines(l present.Language) []string {
	metrics := s.Metrics(l)
	lines := make([]string, 0, len(metrics))
	for _, metric := range metrics {
		lines = append(lines, metric.Label+": "+strconv.Itoa(metric.Value))
	}
	return lines
}

func Title(l present.Language, from time.Time) string {
	return l.Say("群管理简报", "Moderation digest", "グループ管理の集計") + " · " + from.Format(time.DateOnly) + " UTC"
}

// Queue formats only aggregate counts; no case evidence enters the digest.
func (s Counts) Queue(l present.Language) string {
	return fmt.Sprintf(l.Say("当前待处理记录：%d · 待复核申诉：%d", "Current queue: %d cases · %d appeals", "現在の確認待ち：記録 %d 件・申立て %d 件"), s.Waiting, s.Pending)
}
