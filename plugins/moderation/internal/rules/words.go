package rules

import "regexp"

// 命中的原因，后台和群里按它写成人话。
const (
	Contact   = "contact"
	Reach     = "reach"
	Lure      = "lure"
	Trade     = "trade"
	Adult     = "adult"
	Gamble    = "gamble"
	Split     = "split"
	Name      = "name"
	Invite    = "invite"
	Link      = "link"
	Short     = "short"
	Forward   = "forward"
	Quote     = "quote"
	Card      = "card"
	Story     = "story"
	Via       = "via"
	Poll      = "poll"
	QR        = "qr"
	Repeat    = "repeat"
	Newcomer  = "newcomer"
	Custom    = "custom"
	Forbidden = "forbidden"
)

// group 是一类说法。distinct 表示说得越多越可疑，最多到 Score+2。
type group struct {
	rule     string
	score    int
	distinct bool
	pattern  *regexp.Regexp
}

// ordinary 是正常聊天里常见、又会撞上下面规则的说法，先去掉再判断。
var ordinary = regexp.MustCompile(`微信(?:支付|登录|登陆|小程序|公众号|机器人|读书|开发|扫码登录|群助手|版本|客户端|分身|接口)|(?:增|添|参|附|追|叠|更|外|再)加|u\s*盘|导出|支出|退出|输出|突出|接收|回收|验收|吸收|tg机器人|红包(?:插件|功能|脚本)`)

var groups = []group{
	{Contact, 2, false, regexp.MustCompile(`(?:加|\+|联系|找|私|扫码?加?)(?:我|下|个|一下|本人|客服|老师|群主)?(?:的)?(?:微信|薇信|威信|徽信|微芯|薇芯|薇|微|vx|wx|v信|v|qq|q|扣扣|企鹅|飞机|纸飞机|tg|电报)(?:[^a-z]|$)|(?:qq|扣扣|企鹅|q)(?:群|号)?[^0-9a-z]{0,3}[1-9]\d{4,10}|(?:微信|薇信|威信|vx|wx|v信|微信号|薇)(?:号|id)?[^0-9a-z]{0,3}[a-z][a-z0-9_-]{5,19}|(?:tg|telegram|飞机|电报|客服|联系|咨询|业务|对接|合作|频道)[^a-z0-9@\n]{0,6}@[a-z0-9_]{5,}|(?:看|点|戳|进)(?:我)?(?:的)?(?:头像|主页|简介|签名|资料)|(?:contact|write|text|whatsapp|telegram)(?: me| us)?(?: on| at| via)?\s*[:：]?\s*(?:@[a-z0-9_]{5,}|\+\d[\d ]{7,})`)},
	{Reach, 1, false, regexp.MustCompile(`私聊|私我|滴滴我|详聊|详谈|咨询|联系我|加我|扫码|有意者|感兴趣的|(?:dm|inbox|pm|message|contact) (?:me|us)\b`)},
	{Lure, 2, true, regexp.MustCompile(`兼职|日结|(?:日|月|周|时)(?:入|赚|收入)(?:过|约|稳定)?[\d一二三五几上千百万]+|躺赚|稳赚|包赚|秒到账|收益稳定|保底(?:收益|工资)|高收益|(?:0|零)(?:投入|投资|成本|门槛|押金)|无需(?:押金|经验|垫付)|不(?:用)?垫(?:付|资)|副业|刷单|带单|跟单|喊单|带(?:你|大家|您)(?:一起)?(?:赚|搞钱|飞|上岸|回本)|一起(?:赚钱|搞钱|发财)|赚钱(?:项目|机会|方法)|搞钱|领(?:取)?(?:现金|红包|福利|彩金|空投)|免费(?:领|送|体验金)|返佣|返利|高返|招(?:募)?(?:代理|收益|推广|合伙人)|诚招|诚聘|工资(?:日|周)结|在家(?:就能|即可|可)|(?:有|一)(?:部)?手(?:机)?就(?:能|行|可以)|财富自由|内幕消息|翻倍|百倍币|千倍|土狗币|拉人头|推广员|低息|秒批|贷款|无抵押|优惠大放送|限时福利|(?:earn|make|profit|income)[^.\n]{0,30}\d[\d,.k]*\s*\$?\s*(?:usd|usdt|dollars|euros?)?[^.\n]{0,12}(?:daily|weekly|monthly|per (?:day|week|hour|month)|a (?:day|week)|in \d+ (?:hours|days))|guaranteed (?:profit|return|income)s?|double your|passive income|(?:crypto|forex|trading|vip) signals?|financial freedom|work from home|remote job|part[- ]time job|investment (?:plan|platform|company)|claim (?:your |the |free )*(?:airdrop|bonus|reward|tokens?|gift)|free (?:airdrop|usdt|btc|crypto|signals?)|100x|1000x`)},
	{Trade, 3, true, regexp.MustCompile(`(?:出|收|卖|换|兑|售)(?:售|购|换)?(?:usdt|u|泰达币?)(?:[^a-z]|$)|(?:usdt|trx|u币?)(?:承兑|兑换|出售|秒兑|代付|自动发卡)|承兑商|洗钱|洗米|跑分|卡商|四件套|收(?:银行)?卡|出售(?:银行卡|实名|账号|数据)|套现|代开(?:会员|发票|票)|发票代开|(?:办|代办)(?:理)?(?:证件|假证|学历|文凭|驾照)|黑产|灰产|料子|社工库|开盒|查档|手机号(?:定位|查询|机主)|(?:开房|户籍|银行流水)(?:记录)?查询|粉丝号|协议号|老号(?:出售|批发)|(?:群发|拉人|炸群|炸号)(?:器|软件|机器人)|飞机会员|(?:tg|电报|飞机)(?:会员|号|群)(?:代开|批发|出售|购买|代充)|短信轰炸|盗号|代实名|实名认证代过|接码平台|刷粉|涨粉|刷量|(?:cvv|fullz|dumps|carding)\b|bank logs?`)},
	{Adult, 3, true, regexp.MustCompile(`约炮|裸聊|果聊|选妃|外围(?:女|模特)|上门(?:按摩|服务|约)|同城(?:约|交友|上门|妹)|援交|一夜情|成人(?:视频|影片|电影|直播)|无码(?:视频|高清|破解|资源)|福利姬|色情|黄片|少妇|萝莉(?:资源|视频|合集)|幼女|迷药|迷奸|偷拍(?:视频|资源)|国产自拍|激情(?:视频|直播)|(?:nudes?|onlyfans|escorts?|sexy? (?:chat|cam|video)|porn)\b`)},
	{Gamble, 3, true, regexp.MustCompile(`博彩|赌场|赌博平台|真人荷官|百家乐|六合彩|时时彩|体育投注|(?:开户|注册|首充|首存|充值)(?:即)?(?:送|返)|彩金|电子爆奖|(?:pg|jdb|cq9|ag|bbin)电子|pg(?:娱乐|平台)|爆奖|返水|棋牌(?:平台|娱乐|代理)|太阳城|稳赢|包杀|大小单双|(?:online )?casino|sportsbook|betting tips`)},
}

// short 是看不出去哪里的短网址，reach 是加好友和进群的网址。
var (
	shortHosts  = hosts("bit.ly", "tinyurl.com", "is.gd", "v.gd", "goo.su", "cutt.ly", "shorturl.at", "rebrand.ly", "t.ly", "s.id", "dwz.cn", "dwz.mk", "suo.im", "suo.nz", "url.cn", "t.cn", "985.so", "rb.gy", "tiny.cc", "ow.ly", "surl.li", "clck.ru")
	inviteHosts = hosts("chat.whatsapp.com", "wa.me", "api.whatsapp.com", "u.wechat.com", "weixin.qq.com", "qm.qq.com", "jq.qq.com", "discord.gg", "line.me", "qr.alipay.com", "work.weixin.qq.com")
	invitePath  = regexp.MustCompile(`^/(?:\+|joinchat/|addlist/|proxy|socks)`)
)

func hosts(list ...string) map[string]bool {
	out := make(map[string]bool, len(list))
	for _, v := range list {
		out[v] = true
	}
	return out
}
