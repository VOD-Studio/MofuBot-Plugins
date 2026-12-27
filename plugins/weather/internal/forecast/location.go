package forecast

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	geocodingAPI  = "https://geocoding-api.open-meteo.com/v1/"
	placeSource   = "地名来源：[Open-Meteo](https://open-meteo.com/) / [GeoNames](https://www.geonames.org/)（[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)）。"
	freeAPINote   = "免费接口仅限非商业用途，调用受[频率限制](https://open-meteo.com/en/terms)。"
	maxCandidates = 6
)

type locationQuery struct {
	id     int32
	name   string
	region string
}

type place struct {
	ID          int32    `json:"id"`
	Name        string   `json:"name"`
	Latitude    *float64 `json:"latitude"`
	Longitude   *float64 `json:"longitude"`
	Admin1      string   `json:"admin1"`
	Admin2      string   `json:"admin2"`
	Country     string   `json:"country"`
	CountryCode string   `json:"country_code"`
	FeatureCode string   `json:"feature_code"`
	Population  int      `json:"population"`
}

func parseLocation(input string) (locationQuery, error) {
	var query locationQuery
	invalid := errors.New(usage)
	if len(input) > 320 || !utf8.ValidString(input) {
		return query, invalid
	}
	input = strings.TrimSpace(input)
	if utf8.RuneCountInString(input) > 80 || strings.ContainsFunc(input, unicode.IsControl) {
		return query, invalid
	}
	if idText, ok := strings.CutPrefix(input, "#"); ok {
		id, err := strconv.ParseUint(idText, 10, 31)
		if err != nil || id == 0 {
			return query, errors.New("地点编号无效，请使用候选列表中的编号，例如 /weather #1816670。")
		}
		query.id = int32(id)
		return query, nil
	}
	name, region, hasRegion := strings.Cut(strings.ReplaceAll(input, "，", ","), ",")
	query.name, query.region = strings.TrimSpace(name), strings.TrimSpace(region)
	if utf8.RuneCountInString(query.name) < 2 || (hasRegion && query.region == "") || strings.ContainsRune(query.region, ',') {
		return locationQuery{}, invalid
	}
	return query, nil
}

func findPlaces(ctx context.Context, fetch jsonFetcher, query locationQuery) ([]place, error) {
	failed := errors.New("暂时无法查询地名，请稍后再试。")
	if query.id != 0 {
		var result place
		address := geocodingAPI + "get?id=" + strconv.Itoa(int(query.id)) + "&language=zh"
		if err := fetch(ctx, address, &result); err != nil {
			return nil, errors.New("未能查询该地点编号，请检查编号或稍后再试。")
		}
		if result.ID != query.id || !result.valid() {
			return nil, nil
		}
		return []place{result}, nil
	}
	search := func(name string) ([]place, error) {
		if query.region != "" {
			name += ", " + query.region
		}
		params := url.Values{"name": {name}, "language": {"zh"}, "count": {strconv.Itoa(maxCandidates)}}
		var response struct {
			Places []place `json:"results"`
			Error  bool    `json:"error"`
		}
		if err := fetch(ctx, geocodingAPI+"search?"+params.Encode(), &response); err != nil || response.Error {
			return nil, failed
		}
		return slices.DeleteFunc(response.Places, func(result place) bool {
			return !result.valid() || !strings.HasPrefix(result.FeatureCode, "PPL")
		}), nil
	}
	name := query.name
	places, err := search(name)
	if err != nil {
		return nil, err
	}
	// GeoNames 通常收录“北京”而不是“北京市”。仅在原名未命中时再试简称。
	if short, ok := strings.CutSuffix(name, "市"); ok && len(places) == 0 && utf8.RuneCountInString(short) >= 2 {
		name = short
		places, err = search(name)
		if err != nil {
			return nil, err
		}
	}
	// 中文大城市常与附近村落同名。仅在没有其他有明确人口或行政级别的候选时优先主城。
	if len(places) > 1 {
		first := places[0]
		if strings.EqualFold(name, first.Name) && first.Population >= 100000 &&
			(first.FeatureCode == "PPLC" || first.FeatureCode == "PPLA") &&
			!slices.ContainsFunc(places[1:], func(other place) bool {
				return other.CountryCode != first.CountryCode || other.Population != 0 || other.FeatureCode != "PPL"
			}) {
			return places[:1], nil
		}
	}
	return places[:min(len(places), maxCandidates)], nil
}

func (p place) valid() bool {
	return p.ID > 0 && safePlaceName(p.Name) != "" &&
		p.Latitude != nil && *p.Latitude >= -90 && *p.Latitude <= 90 &&
		p.Longitude != nil && *p.Longitude >= -180 && *p.Longitude <= 180
}

func (p place) label() string {
	var parts []string
	for _, value := range [...]string{p.Name, p.Admin2, p.Admin1, p.Country} {
		part := safePlaceName(value)
		if part == "" || slices.ContainsFunc(parts, func(existing string) bool {
			return strings.EqualFold(strings.TrimSuffix(existing, "市"), strings.TrimSuffix(part, "市"))
		}) {
			continue
		}
		parts = append(parts, part)
	}
	if p.Country == "" && len(p.CountryCode) == 2 {
		if code := safePlaceName(p.CountryCode); code != "" {
			parts = append(parts, code)
		}
	}
	return strings.Join(parts, "，")
}

func safePlaceName(value string) string {
	var out strings.Builder
	for i, r := range value {
		if i >= 120 {
			break
		}
		if unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r) || strings.ContainsRune(" -'’.,·()（）・", r) {
			out.WriteRune(r)
		}
	}
	return strings.TrimSpace(out.String())
}

func formatCandidates(places []place) string {
	var out strings.Builder
	out.WriteString("找到多个地点，请加上省州或国家（例如 /weather 巴黎，法国），或用下面的地点编号查询：\n")
	for _, p := range places {
		fmt.Fprintf(&out, "- /weather #%d：%s（%.2f°, %.2f°）\n", p.ID, p.label(), *p.Latitude, *p.Longitude)
	}
	out.WriteString("\n" + placeSource + freeAPINote)
	return out.String()
}
