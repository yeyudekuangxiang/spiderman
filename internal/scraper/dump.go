package scraper

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// maxBodyDump 请求/响应体在全文里最多展示的字节数。
const maxBodyDump = 8192

// dumpRequest 把请求整理成可读全文:请求行 + 头 + 体(超长截断)。
// body 由调用方读出并传入,避免重复消费 req.Body。
func dumpRequest(req *http.Request, body []byte) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", req.Method, req.URL.String())
	writeHeaders(&b, req.Header)
	if len(body) > 0 {
		b.WriteString("\n")
		b.WriteString(truncateBody(body))
	}
	return b.String()
}

// dumpResponse 把响应整理成可读全文:状态行 + 头 + 体(超长截断)。
// body 由调用方读出并传入,避免重复消费 resp.Body。
func dumpResponse(resp *http.Response, body []byte) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", resp.Status)
	writeHeaders(&b, resp.Header)
	if len(body) > 0 {
		b.WriteString("\n")
		b.WriteString(truncateBody(body))
	}
	return b.String()
}

func writeHeaders(b *strings.Builder, h http.Header) {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(b, "%s: %s\n", k, strings.Join(h[k], ", "))
	}
}

func truncateBody(body []byte) string {
	if len(body) > maxBodyDump {
		return string(body[:maxBodyDump]) + "\n…(已截断)"
	}
	return string(body)
}
