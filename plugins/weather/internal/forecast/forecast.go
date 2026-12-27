package forecast

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	forecastAPI       = "https://api.open-meteo.com/v1/forecast"
	currentTimeLayout = "2006-01-02T15:04"
)

type forecast struct {
	Current struct {
		Time        string   `json:"time"`
		Code        *int     `json:"weather_code"`
		Temperature *float64 `json:"temperature_2m"`
		FeelsLike   *float64 `json:"apparent_temperature"`
	} `json:"current"`
	Daily struct {
		Dates         []string   `json:"time"`
		Codes         []*int     `json:"weather_code"`
		Highs         []*float64 `json:"temperature_2m_max"`
		Lows          []*float64 `json:"temperature_2m_min"`
		Precipitation []*float64 `json:"precipitation_sum"`
		Probability   []*int     `json:"precipitation_probability_max"`
	} `json:"daily"`
	Error bool `json:"error"`
}

func fetchForecast(ctx context.Context, fetch jsonFetcher, p place) (forecast, error) {
	params := url.Values{
		"latitude":  {strconv.FormatFloat(*p.Latitude, 'f', -1, 64)},
		"longitude": {strconv.FormatFloat(*p.Longitude, 'f', -1, 64)},
		"timezone":  {"auto"}, "forecast_days": {"4"},
		"temperature_unit": {"celsius"}, "precipitation_unit": {"mm"},
		"current": {"temperature_2m,apparent_temperature,weather_code"},
		"daily":   {"weather_code,temperature_2m_max,temperature_2m_min,precipitation_sum,precipitation_probability_max"},
	}
	var response forecast
	if err := fetch(ctx, forecastAPI+"?"+params.Encode(), &response); err != nil || response.Error {
		return forecast{}, errors.New("暂时无法获取天气数据，请稍后再试。")
	}
	return response, nil
}

func formatForecast(p place, data forecast) (string, error) {
	currentTime, currentErr := time.Parse(currentTimeLayout, data.Current.Time)
	today := currentTime
	if currentErr != nil && len(data.Daily.Dates) > 0 {
		today, _ = time.Parse(time.DateOnly, data.Daily.Dates[0])
	}
	if today.IsZero() {
		return "", errors.New("天气数据缺少有效日期，请稍后再试。")
	}
	var out strings.Builder
	fmt.Fprintf(&out, "%s · 天气（当地时间）\n", p.label())
	if currentErr != nil || (data.Current.Code == nil && data.Current.Temperature == nil && data.Current.FeelsLike == nil) {
		out.WriteString("实况暂缺。\n")
	} else {
		fmt.Fprintf(&out, "实况（%s）：%s，气温 %s，体感 %s。\n", currentTime.Format("01-02 15:04"),
			weatherText(data.Current.Code), formatValue(data.Current.Temperature, "℃"), formatValue(data.Current.FeelsLike, "℃"))
	}
	out.WriteString("\n未来三天（从明天起）：\n")
	for day := 1; day <= 3; day++ {
		date := today.AddDate(0, 0, day).Format(time.DateOnly)
		index := slices.Index(data.Daily.Dates, date)
		code := at(data.Daily.Codes, index)
		high, low := at(data.Daily.Highs, index), at(data.Daily.Lows, index)
		rain, probability := at(data.Daily.Precipitation, index), at(data.Daily.Probability, index)
		if code == nil && high == nil && low == nil && rain == nil && probability == nil {
			fmt.Fprintf(&out, "- %s：预报暂缺。\n", date)
			continue
		}
		fmt.Fprintf(&out, "- %s：%s，最高 %s / 最低 %s，降水量 %s，最高小时降水概率 %s。\n", date,
			weatherText(code), formatValue(high, "℃"), formatValue(low, "℃"), formatRain(rain), formatProbability(probability))
	}
	out.WriteString("\n今日穿衣：" + clothingAdvice(data, today, currentErr == nil) + "\n\n")
	out.WriteString("天气来源：[Open-Meteo](https://open-meteo.com/)（[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)；已将天气代码转为中文）。" + placeSource + "\n")
	out.WriteString("实况为模型估算，预报和穿衣建议仅供参考；恶劣天气请以当地气象预警为准。" + freeAPINote)
	return out.String(), nil
}

func at[T any](values []*T, index int) *T {
	if index < 0 || index >= len(values) {
		return nil
	}
	return values[index]
}

func formatValue(value *float64, unit string) string {
	if value == nil {
		return "—"
	}
	return fmt.Sprintf("%.1f%s", *value, unit)
}

func formatRain(rain *float64) string {
	if rain != nil && *rain < 0 {
		return "—"
	}
	return formatValue(rain, " 毫米")
}

func formatProbability(value *int) string {
	if value == nil || *value < 0 || *value > 100 {
		return "—"
	}
	return strconv.Itoa(*value) + "%"
}

func clothingAdvice(data forecast, today time.Time, hasCurrentTime bool) string {
	index := slices.Index(data.Daily.Dates, today.Format(time.DateOnly))
	temp := at(data.Daily.Lows, index)
	if hasCurrentTime && (data.Current.FeelsLike != nil || data.Current.Temperature != nil) {
		temp = data.Current.FeelsLike
		if temp == nil {
			temp = data.Current.Temperature
		}
	}
	var advice string
	switch {
	case temp == nil:
		advice = "气温暂缺，无法给出具体建议。"
	case *temp <= 0:
		advice = "宜穿羽绒服或厚外套，搭配保暖内层。"
	case *temp < 10:
		advice = "宜穿厚外套，内搭毛衣或抓绒。"
	case *temp < 18:
		advice = "宜穿长袖，搭配可随时脱下的外套。"
	case *temp < 25:
		advice = "可穿轻薄长袖或短袖，怕冷可带薄外套。"
	default:
		advice = "宜穿轻薄透气的衣物。"
	}
	high, low := at(data.Daily.Highs, index), at(data.Daily.Lows, index)
	if high != nil && low != nil && *high-*low >= 10 {
		advice += "昼夜温差较大，建议分层穿搭。"
	}
	rain, probability := at(data.Daily.Precipitation, index), at(data.Daily.Probability, index)
	if (rain != nil && *rain >= 1) || (probability != nil && *probability >= 50 && *probability <= 100) {
		advice += "可带雨具。"
	}
	return advice
}

func weatherText(code *int) string {
	if code == nil {
		return "天气状况暂缺"
	}
	switch *code {
	case 0:
		return "晴"
	case 1:
		return "大致晴朗"
	case 2:
		return "局部多云"
	case 3:
		return "阴"
	case 45, 48:
		return "雾"
	case 51, 53, 55:
		return "毛毛雨"
	case 56, 57:
		return "冻毛毛雨"
	case 61, 63, 65:
		return "雨"
	case 66, 67:
		return "冻雨"
	case 71, 73, 75, 77:
		return "雪"
	case 80, 81, 82:
		return "阵雨"
	case 85, 86:
		return "阵雪"
	case 95, 97:
		return "雷暴"
	case 96, 99:
		return "雷暴伴冰雹"
	default:
		return "天气状况未知"
	}
}
