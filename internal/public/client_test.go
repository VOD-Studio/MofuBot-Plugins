package public

import (
	"errors"
	"net/http"
	"net/url"
	"testing"
)

func TestOnlyPublicConnections(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "10.0.0.1", "[::ffff:192.168.1.1]", "[::1]", "[fd00::1]", "[64:ff9b::a00:1]", "169.254.169.254", "100.64.0.1", "198.18.0.1", "0.1.2.3", "[2002:a00:1::]"} {
		if err := checkIP("tcp", host+":443", nil); !errors.Is(err, errPrivate) {
			t.Errorf("不应连接 %s：%v", host, err)
		}
	}
	for _, host := range []string{"1.1.1.1", "[2606:4700:4700::1111]"} {
		if err := checkIP("tcp", host+":443", nil); err != nil {
			t.Errorf("应允许公网服务 %s：%v", host, err)
		}
	}
}

func TestOnlyFixedAPIsCanUseProxy(t *testing.T) {
	for _, host := range []string{"api.bgm.tv.invalid", "api.bgm.tv.", "bgm.tv", "192.168.0.1", "localhost"} {
		if fixedAPI(host) {
			t.Errorf("不应委托代理解析 %q", host)
		}
	}
	req, err := http.NewRequest(http.MethodGet, "https://api.bgm.tv/calendar", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !fixedAPI(req.URL.Hostname()) {
		t.Fatal("放送表未使用固定来源")
	}
	next, err := http.NewRequest(http.MethodGet, "https://localhost/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := proxied.CheckRedirect(next, []*http.Request{req}); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatalf("代理不应跟随来源跳转到 %s", next.URL)
	}
}

func TestRedirectConstraints(t *testing.T) {
	for _, target := range []string{"http://example.org", "https://u:secret@example.org/", "https://example.org:8443"} {
		if _, err := Get(t.Context(), target, 10); !errors.Is(err, errPrivate) {
			t.Errorf("初始地址 %q：%v", target, err)
		}
		u, err := url.Parse(target)
		if err != nil {
			t.Fatal(err)
		}
		if err := client.CheckRedirect(&http.Request{URL: u}, nil); !errors.Is(err, errPrivate) {
			t.Errorf("跳转地址 %q：%v", target, err)
		}
	}
}
