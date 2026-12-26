package main

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

const beijingPlaces = `{"results":[
	{"id":1816670,"name":"北京","latitude":39.9075,"longitude":116.39723,"feature_code":"PPLC","country_code":"CN","country":"中国","admin1":"北京市","population":18960744},
	{"id":8404324,"name":"北京","latitude":30.72608,"longitude":108.67483,"feature_code":"PPL","country_code":"CN","country":"中国","admin1":"重庆市"}
]}`

const partialForecast = `{
	"current":{"time":"2026-12-31T23:45","temperature_2m":0,"apparent_temperature":-3.2,"weather_code":0},
	"daily":{"time":["2026-12-31","2027-01-01","2027-01-03"],"temperature_2m_max":[11,3,7],"temperature_2m_min":[-4,-6],"weather_code":[3,71,101],"precipitation_sum":[2,5.4],"precipitation_probability_max":[60,80,null]}
}`

func TestChineseCityForecastAcrossLocalYearBoundary(t *testing.T) {
	var searched []string
	fetch := func(_ context.Context, address string, dst any) error {
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		query := u.Query()
		switch u.Host + u.Path {
		case "geocoding-api.open-meteo.com/v1/search":
			searched = append(searched, query.Get("name"))
			if query.Get("language") != "zh" {
				t.Fatalf("geocoding language = %q", query.Get("language"))
			}
			if query.Get("name") == "北京市" {
				return json.Unmarshal([]byte(`{"generationtime_ms":0.1}`), dst)
			}
			return json.Unmarshal([]byte(beijingPlaces), dst)
		case "api.open-meteo.com/v1/forecast":
			if query.Get("latitude") != "39.9075" || query.Get("longitude") != "116.39723" ||
				query.Get("timezone") != "auto" || query.Get("forecast_days") != "4" {
				t.Fatalf("unexpected forecast parameters: %v", query)
			}
			return json.Unmarshal([]byte(partialForecast), dst)
		default:
			t.Fatalf("unexpected request: %s", address)
			return nil
		}
	}
	result, err := newPlugin(fetch).Commands[0].Run(t.Context(), "北京市", plugin.Scope{})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(searched, " "); got != "北京市 北京" {
		t.Fatalf("unexpected searches: %s", got)
	}
	assertContains(t, result.Text,
		"北京，中国", "实况（12-31 23:45）：晴，气温 0.0℃，体感 -3.2℃",
		"2027-01-01：雪，最高 3.0℃ / 最低 -6.0℃，降水量 5.4 毫米，最高小时降水概率 80%",
		"2027-01-02：预报暂缺", "2027-01-03：天气状况未知，最高 7.0℃ / 最低 —，降水量 —",
		"羽绒服", "可带雨具", "https://open-meteo.com/", "https://www.geonames.org/", "仅限非商业用途")
	if strings.Contains(result.Text, "- 2026-12-31：") {
		t.Fatalf("today should not count toward the next three days: %s", result.Text)
	}
}

func TestAmbiguousPlaceWaitsForLocationNumber(t *testing.T) {
	p := newPlugin(func(_ context.Context, address string, dst any) error {
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		switch u.Path {
		case "/v1/search":
			return json.Unmarshal([]byte(`{"results":[
				{"id":2988507,"name":"巴黎","latitude":48.85,"longitude":2.35,"feature_code":"PPLC","country_code":"FR","country":"法国","population":2138551},
				{"id":4717560,"name":"Paris","latitude":33.66,"longitude":-95.56,"feature_code":"PPLA2","country_code":"US","country":"美国","admin1":"得克萨斯州","population":24782}
			]}`), dst)
		case "/v1/get":
			if u.Query().Get("id") != "4717560" {
				t.Fatalf("wrong location id in %s", address)
			}
			return json.Unmarshal([]byte(`{"id":4717560,"name":"Paris","latitude":33.66,"longitude":-95.56,"country":"美国","admin1":"得克萨斯州"}`), dst)
		case "/v1/forecast":
			if u.Query().Get("longitude") != "-95.56" {
				t.Fatalf("weather queried before choosing a location or for the wrong location: %s", address)
			}
			return json.Unmarshal([]byte(partialForecast), dst)
		default:
			t.Fatalf("unexpected request: %s", address)
			return nil
		}
	})
	result, err := p.Tools[0].Run(t.Context(), json.RawMessage(`{"city":"Paris"}`), plugin.Scope{})
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, result.Text, "找到多个地点", "/天气 #2988507：巴黎，法国", "/天气 #4717560：Paris，得克萨斯州，美国")
	if strings.Contains(result.Text, "实况") {
		t.Fatalf("ambiguous location unexpectedly has a forecast: %s", result.Text)
	}
	result, err = p.Tools[0].Run(t.Context(), json.RawMessage(`{"city":"#4717560"}`), plugin.Scope{})
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, result.Text, "Paris，得克萨斯州，美国", "实况")
}

func TestChineseQualifierAndMissingCoordinates(t *testing.T) {
	p := newPlugin(func(_ context.Context, address string, dst any) error {
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		if u.Path != "/v1/search" || u.Query().Get("name") != "杭州, 浙江" {
			t.Fatalf("unexpected geocoding request: %s", address)
		}
		return json.Unmarshal([]byte(`{"results":[{"id":1808926,"name":"杭州","longitude":120.16,"feature_code":"PPLA"}]}`), dst)
	})
	result, err := p.Commands[0].Run(t.Context(), "杭州，浙江", plugin.Scope{})
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, result.Text, "未找到匹配地点")
}

func TestInvalidWeatherQueryDoesNotCallProvider(t *testing.T) {
	p := newPlugin(func(context.Context, string, any) error {
		t.Fatal("provider called for invalid input")
		return nil
	})
	for _, input := range []string{"", "京", "北京，", "北京，河北，中国", "北\n京", "#0", "#2147483648", strings.Repeat("北", 81)} {
		if _, err := p.Commands[0].Run(t.Context(), input, plugin.Scope{}); err == nil {
			t.Errorf("invalid city %q was accepted", input)
		}
	}
}

func assertContains(t *testing.T, got string, fragments ...string) {
	t.Helper()
	for _, fragment := range fragments {
		if !strings.Contains(got, fragment) {
			t.Errorf("expected %q in response:\n%s", fragment, got)
		}
	}
}
