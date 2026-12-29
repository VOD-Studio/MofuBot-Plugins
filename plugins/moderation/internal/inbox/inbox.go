// Package inbox 受理成员的举报和申诉，向管理员提供私聊面板。处罚由群管复核后执行。
package inbox

import (
	"context"
	"sync"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
)

// Inbox 保存一次插件运行期间的投递、限频和私聊会话。
type Inbox struct {
	host     *plugin.Host
	now      func() time.Time
	deciding *sync.Mutex
	deliver  func(context.Context, string, *record.Case)

	mu        sync.Mutex
	panels    map[string]panelSession
	reports   map[string][]time.Time
	reporting map[string]struct{}
}

// Init 在宿主就绪后绑定。写入案件和管理员裁决使用同一把锁，投递在锁外进行。
func (g *Inbox) Init(host *plugin.Host, now func() time.Time, deciding *sync.Mutex, deliver func(context.Context, string, *record.Case)) {
	g.host, g.now, g.deciding, g.deliver = host, now, deciding, deliver
	g.panels = make(map[string]panelSession)
	g.reports = make(map[string][]time.Time)
	g.reporting = make(map[string]struct{})
}

// Prune 移除过期的限频和私聊状态，不影响持久化案件。
func (g *Inbox) Prune(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for key, at := range g.reports {
		if len(at) == 0 || now.Sub(at[len(at)-1]) >= 10*time.Minute {
			delete(g.reports, key)
		}
	}
	for key, panel := range g.panels {
		if !now.Before(panel.until) {
			delete(g.panels, key)
		}
	}
}
