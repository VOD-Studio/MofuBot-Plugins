package almanac

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/6tail/lunar-go/calendar"
	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/internal/dates"
)

func describeDate(now time.Time, input string) (plugin.Result, error) {
	if len(input) > 128 {
		return plugin.Result{}, errors.New("用法：/calendar [YYYY-MM-DD]，只接受一个日期。")
	}
	today := dates.Day(now)
	day := today
	if value := strings.TrimSpace(input); value != "" {
		parsed, err := time.ParseInLocation(time.DateOnly, value, dates.China)
		if err != nil || parsed.Format(time.DateOnly) != value {
			return plugin.Result{}, errors.New("请输入有效的 YYYY-MM-DD 日期，例如 /calendar 2027-02-06。")
		}
		day = parsed
	}
	if day.Year() < 1901 || day.Year() > 2099 {
		return plugin.Result{}, errors.New("万年历仅支持 1901-01-01 至 2099-12-31。")
	}

	// lunar-go guards its shared LunarYear cache; calendar values remain local to this call.
	solar := calendar.NewSolarFromYmd(day.Year(), int(day.Month()), day.Day())
	lunar := solar.GetLunar()
	distance := "就是今天"
	if days := dates.DaysBetween(today, day); days > 0 {
		distance = fmt.Sprintf("距今天还有 %d 天", days)
	} else if days < 0 {
		distance = fmt.Sprintf("已经过去 %d 天", -days)
	}

	term := lunar.GetJieQi()
	var festivals []string
	for e := solar.GetFestivals().Front(); e != nil; e = e.Next() {
		festivals = append(festivals, e.Value.(string))
	}
	for e := lunar.GetFestivals().Front(); e != nil; e = e.Next() {
		festivals = append(festivals, e.Value.(string))
	}
	if term == "清明" {
		festivals = append(festivals, "清明节")
	}
	festivalText := "无收录的节日"
	if len(festivals) > 0 {
		festivalText = strings.Join(festivals, "、")
	}
	if term == "" {
		term = "当天无节气"
	}
	if next := lunar.GetNextJieQiByWholeDay(true); next != nil {
		date := next.GetSolar()
		nextDay := time.Date(date.GetYear(), time.Month(date.GetMonth()), date.GetDay(), 0, 0, 0, 0, dates.China)
		term += fmt.Sprintf("；下个节气：%s（%s，距查询日 %d 天）", next.GetName(), nextDay.Format(time.DateOnly), dates.DaysBetween(day, nextDay))
	}

	return plugin.Result{Text: fmt.Sprintf("%s %s（北京时间）\n农历：%s年（%s）%s月%s\n节气：%s\n节日：%s\n中国大陆排班：%s\n日期：%s\n数据：%s",
		day.Format(time.DateOnly), dates.WeekdayName(day), lunar.GetYearInGanZhi(), lunar.GetYearShengXiao(), lunar.GetMonthInChinese(), lunar.GetDayInChinese(),
		term, festivalText, dates.ScheduleFor(day), distance, dates.Source)}, nil
}
