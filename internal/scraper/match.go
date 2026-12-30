package scraper

import (
	"net/http"
	"strings"
)

// hostOnly 去掉 host 里的端口并转小写。对 IPv6 字面量尽量不误伤。
func hostOnly(host string) string {
	host = strings.TrimSpace(host)
	if i := strings.LastIndexByte(host, ':'); i >= 0 && !strings.Contains(host[i+1:], "]") {
		host = host[:i]
	}
	return strings.ToLower(host)
}

// hostOf 取请求的目标 host:优先用绝对 URL 里的 Host(代理场景常见),
// 否则退回 Host 头。
func hostOf(r *http.Request) string {
	if r.URL != nil && r.URL.Host != "" {
		return r.URL.Host
	}
	return r.Host
}

// matches 判断请求是否命中规则:
//   - domain 精确匹配(忽略端口、大小写)
//   - path 非空时精确匹配 r.URL.Path(该字段天然不含 query 与 fragment)
//   - method 非空时需一致(忽略大小写)
func (rl Rule) matches(r *http.Request) bool {
	if !rl.Enabled {
		return false
	}
	if hostOnly(hostOf(r)) != hostOnly(rl.Domain) {
		return false
	}
	if rl.Path != "" && r.URL.Path != rl.Path {
		return false
	}
	if rl.Method != "" && !strings.EqualFold(r.Method, rl.Method) {
		return false
	}
	return true
}
