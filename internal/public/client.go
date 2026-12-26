// Package public 只允许插件从公网 HTTPS 服务读取有大小上限的资料。
package public

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"syscall"
	"time"
)

var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"),
}

var globalV6 = netip.MustParsePrefix("2000::/3")

// 在建立连接时检查实际解析到的 IP，而不是在请求前单独查一次 DNS。
func checkIP(_, addr string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(addr)
	if err != nil {
		return err
	}
	a := ap.Addr().Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || (a.Is6() && !globalV6.Contains(a)) {
		return errPrivate
	}
	for _, block := range reserved {
		if block.Contains(a) {
			return errPrivate
		}
	}
	return nil
}

var errPrivate = errors.New("只能读取公开的 HTTPS 地址")

func checkURL(u *url.URL) error {
	if u.Scheme != "https" || u.Hostname() == "" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return errPrivate
	}
	return nil
}

var client = &http.Client{
	Timeout: 15 * time.Second,
	Transport: &http.Transport{
		DialContext:            (&net.Dialer{Timeout: 6 * time.Second, Control: checkIP}).DialContext,
		ForceAttemptHTTP2:      true,
		IdleConnTimeout:        30 * time.Second,
		TLSHandshakeTimeout:    6 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 4 {
			return errors.New("重定向次数过多")
		}
		req.Header.Del("Referer")
		return checkURL(req.URL)
	},
}

// 代理负责解析目标地址，本地无法再校验目标 IP。只给代码中固定的 API
// 使用代理，并禁止它们借重定向换目标。订阅源始终走逐次校验 IP 的直连。
var proxied = &http.Client{
	Timeout: client.Timeout,
	Transport: &http.Transport{
		Proxy:                  http.ProxyFromEnvironment,
		DialContext:            (&net.Dialer{Timeout: 6 * time.Second}).DialContext,
		ForceAttemptHTTP2:      true,
		IdleConnTimeout:        30 * time.Second,
		TLSHandshakeTimeout:    6 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func fixedAPI(host string) bool {
	switch host {
	case "api.bgm.tv", "api.frankfurter.dev", "geocoding-api.open-meteo.com", "api.open-meteo.com",
		"hacker-news.firebaseio.com", "wikimedia.org":
		return true
	}
	return false
}

// Get 不把可能含查询内容或凭据的 URL 交给模型或聊天用户。
func Get(ctx context.Context, address string, limit int64) ([]byte, error) {
	return get(ctx, address, limit, false)
}

func get(ctx context.Context, address string, limit int64, api bool) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil || checkURL(req.URL) != nil {
		return nil, errPrivate
	}
	req.Header.Set("User-Agent", "VOD-Studio/MofuBot-Plugins/1.0 (https://github.com/VOD-Studio/MofuBot-Plugins)")
	c := client
	if api && fixedAPI(req.URL.Hostname()) {
		proxy, err := http.ProxyFromEnvironment(req)
		if err != nil {
			return nil, errors.New("HTTPS 代理配置不正确")
		}
		if proxy != nil {
			c = proxied
		}
	}
	resp, err := c.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, errPrivate) {
			return nil, errPrivate
		}
		return nil, errors.New("暂时无法连接数据源")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("数据源返回 HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, errors.New("未能读完数据")
	}
	if int64(len(data)) > limit {
		return nil, errors.New("返回内容太大")
	}
	return data, nil
}

func JSON(ctx context.Context, address string, dst any) error {
	data, err := get(ctx, address, 4<<20, true)
	if err != nil {
		return err
	}
	if json.Unmarshal(data, dst) != nil {
		return errors.New("数据源返回的格式不正确")
	}
	return nil
}
