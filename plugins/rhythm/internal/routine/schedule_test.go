package routine

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func TestLocalRoutines(t *testing.T) {
	for _, tc := range []struct{ routine, utc, want string }{
		{"standard", "2026-03-08 22:59", "在睡觉"},
		{"standard", "2026-03-08 23:00", "刚起床"},
		{"standard", "2026-03-09 01:00", "手头有些事"},
		{"standard", "2026-03-08 02:00", "周末空闲"},
		{"standard", "2026-03-09 04:15", "午休中"},
		{"standard", "2026-03-09 14:59", "准备睡了"},
		{"standard", "2026-03-09 15:00", "在睡觉"},
		{"early", "2026-03-09 14:00", "在睡觉"},
		{"early", "2026-03-09 22:00", "刚起床"},
		{"late", "2026-03-09 16:59", "准备睡了"},
		{"late", "2026-03-09 17:00", "在睡觉"},
		{"late", "2026-03-10 01:00", "刚起床"},
	} {
		s, err := configure(map[string]any{"routine": tc.routine, "cold": "off"})
		if err != nil {
			t.Fatal(err)
		}
		at, err := time.Parse("2006-01-02 15:04", tc.utc)
		if err != nil {
			t.Fatal(err)
		}
		note := s.note(at, "site", "role")
		if !strings.Contains(note, tc.want) || strings.Contains(note, "感冒") {
			t.Errorf("%s %s UTC：%s", tc.routine, tc.utc, note)
		}
	}
}

func TestPlansSurviveRestartAndMidnight(t *testing.T) {
	config := map[string]any{"routine": "late", "cold": "off", "timezone": "UTC"}
	s, err := configure(config)
	if err != nil {
		t.Fatal(err)
	}
	morning := time.Date(2026, 1, 6, 9, 0, 0, 0, time.UTC)
	before := s.note(morning, "site", "role")
	restarted, err := configure(config)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range plans {
		if strings.Contains(before, p.before) {
			for _, hours := range []int{13, 15} {
				note := restarted.note(morning.Add(time.Duration(hours)*time.Hour), "site", "role")
				if !strings.Contains(note, p.after) {
					t.Fatalf("日程前后不一致：%s → %s", before, note)
				}
			}
			return
		}
	}
	t.Fatalf("早上没有安排：%s", before)
}

func TestColdFollowsLocalDatesAcrossDST(t *testing.T) {
	s, err := configure(map[string]any{"cold": "2026-03-07", "timezone": "America/New_York"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ utc, want string }{
		{"2026-03-07 04:59", ""},
		{"2026-03-07 05:00", "刚着凉"},
		{"2026-03-08 18:00", "把今天的安排推迟了"},
		{"2026-03-09 03:59", "感冒还没好"},
		{"2026-03-09 04:00", "已经好转"},
		{"2026-03-10 04:00", ""},
	} {
		at, err := time.Parse("2006-01-02 15:04", tc.utc)
		if err != nil {
			t.Fatal(err)
		}
		note := s.note(at, "site", "role")
		if !strings.Contains(note, tc.want) || tc.want == "" && (strings.Contains(note, "感冒") || strings.Contains(note, "着凉")) {
			t.Errorf("%s UTC：%s", tc.utc, note)
		}
	}
}

func TestOccasionalColdDoesNotReroll(t *testing.T) {
	s, err := configure(nil)
	if err != nil {
		t.Fatal(err)
	}
	date := time.Date(2026, 1, 1, 15, 0, 0, 0, s.zone)
	for i := range 71 {
		at := date.AddDate(0, 0, i)
		if !strings.Contains(s.note(at, "site", "role"), "着凉") {
			continue
		}
		for offset, want := range []string{"着凉", "感冒还没好", "感冒已经好转"} {
			for _, hour := range []int{-5, 4} {
				if !strings.Contains(s.note(at.AddDate(0, 0, offset).Add(time.Duration(hour)*time.Hour), "site", "role"), want) {
					t.Fatalf("第 %d 天没有保持 %s", offset+1, want)
				}
			}
		}
		return
	}
	t.Fatal("自动模式没有出现一次感冒")
}

func TestInvalidSchedule(t *testing.T) {
	for _, config := range []map[string]any{{"timezone": "Not/AZone"}, {"routine": "night"}, {"cold": "2026-02-29"}} {
		if _, err := configure(config); err == nil {
			t.Fatalf("接受了无效配置 %v", config)
		}
	}
}

func TestStateSnapshotBehaviorAndVoice(t *testing.T) {
	s, err := configure(map[string]any{"routine": "standard", "cold": "2026-03-07", "timezone": "Asia/Shanghai"})
	if err != nil {
		t.Fatal(err)
	}
	// 睡眠时段（本地 02:30）：软沉默且频率为 0，带困倦声音提示。
	sleepAt := time.Date(2026, 3, 6, 18, 30, 0, 0, time.UTC)
	snap := s.snapshot(sleepAt, "site-1", "persona-abc", "莫芙")
	if snap.ScopeKind != plugin.PerPersona || snap.Traits == nil || snap.Traits.WakeState != "sleeping" {
		t.Fatalf("睡眠快照状态不正确：%+v", snap)
	}
	if snap.Behavior == nil || snap.Behavior.Silence == nil || snap.Behavior.Silence.Mode != plugin.SilenceSoft {
		t.Fatalf("睡眠应产出软沉默建议：%+v", snap.Behavior)
	}
	if snap.Behavior.FrequencyFactor == nil || *snap.Behavior.FrequencyFactor != 0 {
		t.Fatalf("睡眠发言倍率应为 0：%+v", snap.Behavior)
	}
	if snap.VoiceCue == nil || snap.VoiceCue.Cue != "yawn" {
		t.Fatalf("睡眠唤醒应带困倦声音提示：%+v", snap.VoiceCue)
	}
	if validUntil, err := time.Parse(time.RFC3339, snap.ValidUntil); err != nil || !validUntil.After(sleepAt) {
		t.Fatalf("ValidUntil 无效：%q %v", snap.ValidUntil, err)
	}

	// 感冒第二天白天（本地 15:00）：物理标签含 cold、频率降为 0.5、声音带轻微鼻音。
	coldPeak := time.Date(2026, 3, 8, 7, 0, 0, 0, time.UTC)
	coldSnap := s.snapshot(coldPeak, "site-1", "persona-abc", "莫芙")
	if coldSnap.Traits == nil || !slices.Contains(coldSnap.Traits.PhysicalTags, "cold") {
		t.Fatalf("感冒第二天应标记 cold 标签：%+v", coldSnap.Traits)
	}
	if coldSnap.Behavior == nil || coldSnap.Behavior.FrequencyFactor == nil || *coldSnap.Behavior.FrequencyFactor != 0.5 {
		t.Fatalf("感冒高峰频率倍率应为 0.5：%+v", coldSnap.Behavior)
	}
	if coldSnap.VoiceCue == nil || coldSnap.VoiceCue.Cue != "sniff" {
		t.Fatalf("感冒高峰应带鼻音提示：%+v", coldSnap.VoiceCue)
	}
}

func TestPersonaIDContinuityAcrossRename(t *testing.T) {
	s, err := configure(map[string]any{"routine": "standard", "cold": "off", "timezone": "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 4, 10, 15, 0, 0, 0, time.UTC)
	a := s.snapshot(at, "site-1", "persona-fixed-1", "莫芙")
	b := s.snapshot(at, "site-1", "persona-fixed-1", "小莫新名字")
	if a.Summary != b.Summary || a.Behavior.ContextNote != b.Behavior.ContextNote {
		t.Fatalf("人设改名后按稳定 PersonaID 应保持同一日常：%q vs %q", a.Behavior.ContextNote, b.Behavior.ContextNote)
	}
}
