// Package review 处理管理员裁决、二次确认、撤销和处置通知。
package review

import (
	"context"
	"sync"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/inbox"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

// MemberAction 在成员锁内执行。处置影响新人验证时，先让旧验证按钮失效。
type MemberAction func(ctx context.Context, group telegram.Group, person string, replaceCheck bool, act func() error) error

// Desk 让同一条记录的受理、确认、撤销和到期处理串行写入。
type Desk struct {
	host       *plugin.Host
	now        func() time.Time
	withMember MemberAction
	readPolicy sync.Locker
	warn       func(string, error)

	inbox         inbox.Inbox
	deciding      sync.Mutex
	confirmations map[string]confirmation

	mu     sync.Mutex
	silent map[string]time.Time
}

// Init 在宿主就绪后接入与自动群管共用的成员操作和规则读锁。
func (g *Desk) Init(host *plugin.Host, now func() time.Time, member MemberAction, readPolicy sync.Locker, warn func(string, error)) {
	g.host, g.now, g.withMember, g.readPolicy, g.warn = host, now, member, readPolicy, warn
	g.silent = make(map[string]time.Time)
	g.inbox.Init(host, now, &g.deciding, g.deliverReport)
}
