package policy

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/storage"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

// Person 是群里的一个人，用来判断是新人还是老成员。
type Person struct {
	Name     string `json:"name,omitempty"`
	Username string `json:"username,omitempty"`
	// First 是第一次见到，Joined 是进群的时间，不知道时为 0。
	First     int64 `json:"first"`
	Joined    int64 `json:"joined,omitempty"`
	Observing bool  `json:"observing,omitempty"`
	// Count 是说过几句没有问题的话，够老成员以后不再增加。
	Count int   `json:"count,omitempty"`
	Seen  int64 `json:"seen"`
	// Trusted 是管理员说过放行的人。
	Trusted bool `json:"trusted,omitempty"`
	// 新计次用 Unix 纳秒精确撤回，旧记录里的 Unix 秒继续有效。
	Strikes []int64 `json:"strikes,omitempty"`
	Trial   []int64 `json:"trial,omitempty"`
	// Burst 是离上次被罚不久，接着又发了几条；试运行独立累计。
	Burst      int `json:"burst,omitempty"`
	TrialBurst int `json:"trial_burst,omitempty"`
}

// burstFor 里接着发的几条算同一次，只删消息，免得一口气发三条就直接到最重的一步。发到 burstMost 条才再算一次。
const (
	burstFor  = 2 * time.Minute
	burstMost = 5
)

// Strike 记一次，返回累计次数和本案的计次标记；短时间连发多数只删消息。
func (p *Person) Strike(s Settings, now time.Time) (int, int64) {
	list, burst := &p.Trial, &p.TrialBurst
	if s.Enforce {
		list, burst = &p.Strikes, &p.Burst
		p.Count = min(p.Count, 2) // 正式拦截的成员重新当作新人看
	}
	cut := now.Add(-time.Duration(s.ForgetDays) * 24 * time.Hour)
	*list = slices.DeleteFunc(*list, func(at int64) bool { return StrikeTime(at).Before(cut) })
	at := now.UnixNano()
	if n := len(*list); n > 0 {
		last := StrikeTime((*list)[n-1])
		if now.Sub(last) < burstFor {
			(*burst)++
			if *burst < burstMost {
				return 0, -1
			}
		}
		at = max(at, last.UnixNano()+1)
	}
	*burst = 0
	*list = append(*list, at)
	return len(*list), at
}

func StrikeTime(at int64) time.Time {
	if at < 1_000_000_000_000 {
		return time.Unix(at, 0)
	}
	return time.Unix(0, at)
}

// Forgive 只撤回当前广告案的那一次，不影响同群同一秒内的其他案。
func (p *Person) Forgive(c record.Case) {
	if c.Kind != record.KindAd || c.StrikeAt < 0 {
		return
	}
	at := cmp.Or(c.StrikeAt, c.At)
	list, burst := &p.Strikes, &p.Burst
	if c.StrikeTrial || (c.StrikeAt == 0 && c.State == record.Trial) {
		list, burst = &p.Trial, &p.TrialBurst
	}
	if i := slices.Index(*list, at); i >= 0 {
		*list = slices.Delete(*list, i, i+1)
		*burst = 0
	}
}

// Fresh 表示还算新人。早就进群但没怎么说过话的也算，不少广告号会先躺几天。
func (p Person) Fresh(s Settings, now time.Time) bool {
	since := cmp.Or(p.Joined, p.First)
	return p.Count < 3 || now.Unix()-since < int64(s.NewHours)*3600
}

func (p Person) Old(s Settings, now time.Time) bool {
	if p.Observing && now.Unix()-p.Joined < int64(s.NewHours)*3600 {
		return false
	}
	return s.OldDays > 0 && p.Count >= s.OldMessages && now.Unix()-p.First >= int64(s.OldDays)*86400
}

var People = plugin.Collection[Person]{Name: "people", Scope: plugin.PerPlugin}

// EachUsername supplies historical candidates without treating the stored handle as proof.
func EachUsername(ctx context.Context, host *plugin.Host, group telegram.Group, handle string, visit func(string) bool) error {
	prefix := group.Key() + "|"
	return storage.Each(ctx, host, People, prefix, func(e plugin.Entry[Person]) bool {
		return !strings.EqualFold(e.Value.Username, handle) || visit(strings.TrimPrefix(e.Key, prefix))
	})
}

// ClearStrikes removes only strikes that existed when the pardon started.
func (p *Person) ClearStrikes(through time.Time) {
	dropOld := func(at int64) bool { return !StrikeTime(at).After(through) }
	p.Strikes, p.Trial = slices.DeleteFunc(p.Strikes, dropOld), slices.DeleteFunc(p.Trial, dropOld)
	if len(p.Strikes) == 0 {
		p.Burst = 0
	}
	if len(p.Trial) == 0 {
		p.TrialBurst = 0
	}
}
