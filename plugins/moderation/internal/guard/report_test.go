package guard

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
)

const reportReceipt = "举报请求已收到，谢谢。"

func TestReportRateAndDuplicatesDoNotDiscloseStatus(t *testing.T) {
	f := start(t, nil)
	person := plugin.ChatPerson{ID: "telegram:80", Name: "唯一举报者名"}
	other := plugin.ChatPerson{ID: "telegram:81", Name: "另外一人"}
	for i := range 5 {
		f.room.Put(plugin.ChatMessage{ID: fmt.Sprintf("original-%d", i), Text: "原消息", Sender: stranger})
	}
	for _, id := range []string{"original-0", "original-0", "original-0", "original-1", "original-2", "original-3"} {
		if got := f.order(person, "report", "", id); got != reportReceipt {
			t.Fatalf("新举报、重复和超额回执应该相同：%s", got)
		}
	}
	var first string
	if list := f.cases(); len(list) != 3 {
		t.Fatalf("重复不占新消息额度，第四条新消息不应登记：%+v", list)
	} else {
		for _, e := range list {
			if len(e.Value.Reporters) != 1 || e.Value.Reporters[0] != person.ID {
				t.Fatalf("一人只登记一次：%+v", e.Value)
			}
			if e.Value.MessageID == "original-0" {
				first = e.Key
			}
		}
	}
	if _, err := f.g.review.Decide(t.Context(), first, record.Ignore, owner.Name, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.order(other, "report", "", "original-0"); got != reportReceipt {
		t.Fatalf("不能泄露已处理的状态：%s", got)
	}
	if got := f.order(other, "report", "", "original-3"); got != reportReceipt {
		t.Fatalf("不应因别人的限频拒绝另一个人：%s", got)
	}
	f.at = f.at.Add(10 * time.Minute)
	if got := f.order(person, "report", "", "original-4"); got != reportReceipt || len(f.cases()) != 5 {
		t.Fatalf("举报额度到期应恢复：%s，案件 %+v", got, f.cases())
	}
	for _, card := range f.room.Posts() {
		for _, private := range []string{person.ID, person.Name, other.ID, other.Name} {
			if strings.Contains(card.Text, private) {
				t.Fatalf("群卡和管理员私信不应附带举报人：%s", card.Text)
			}
		}
	}
	f.expect()
}
