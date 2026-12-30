package scraper

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/tidwall/gjson"
)

var bracketIdx = regexp.MustCompile(`\[(\d+)\]`)

// normalizeJSONPath 把用户友好的 JSON 路径转成 gjson 语法:
// 去掉开头的 "body." / "$." / "$" 前缀,把 [n] 下标转成 .n。
//
//	body.data.list[0].token -> data.list.0.token
func normalizeJSONPath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "$.")
	p = strings.TrimPrefix(p, "$")
	p = strings.TrimPrefix(p, "body.")
	p = bracketIdx.ReplaceAllString(p, ".$1")
	p = strings.TrimPrefix(p, ".")
	return p
}

// readAndReset 读出 body 全部字节并把 body 复位成可再次读取,
// 这样抓取之后代理仍能把原始请求/响应继续转发。
func readAndReset(rc *io.ReadCloser) ([]byte, error) {
	if rc == nil || *rc == nil {
		return nil, nil
	}
	b, err := io.ReadAll(*rc)
	_ = (*rc).Close()
	*rc = io.NopCloser(bytes.NewReader(b))
	return b, err
}

// extractFromRequest 按规则从请求取值;需要 body 时会读取并复位 req.Body。
func extractFromRequest(rl Rule, req *http.Request) (string, error) {
	switch rl.Source {
	case SourceRequestHeader:
		if v := req.Header.Get(rl.Key); v != "" {
			return v, nil
		}
		return "", fmt.Errorf("请求头 %q 为空", rl.Key)
	case SourceRequestJSON:
		b, err := readAndReset(&req.Body)
		if err != nil {
			return "", err
		}
		return fromJSON(b, rl.Key)
	case SourceRequestForm:
		b, err := readAndReset(&req.Body)
		if err != nil {
			return "", err
		}
		return fromForm(b, rl.Key)
	default:
		return "", fmt.Errorf("来源 %q 不是请求类", rl.Source)
	}
}

// extractFromResponse 按规则从响应取值;需要 body 时会读取并复位 resp.Body。
func extractFromResponse(rl Rule, resp *http.Response) (string, error) {
	switch rl.Source {
	case SourceResponseHeader:
		if v := resp.Header.Get(rl.Key); v != "" {
			return v, nil
		}
		return "", fmt.Errorf("响应头 %q 为空", rl.Key)
	case SourceResponseJSON:
		b, err := readAndReset(&resp.Body)
		if err != nil {
			return "", err
		}
		return fromJSON(b, rl.Key)
	default:
		return "", fmt.Errorf("来源 %q 不是响应类", rl.Source)
	}
}

func fromJSON(body []byte, key string) (string, error) {
	path := normalizeJSONPath(key)
	res := gjson.GetBytes(body, path)
	if !res.Exists() {
		return "", fmt.Errorf("JSON 路径 %q 未取到值", path)
	}
	return res.String(), nil
}

func fromForm(body []byte, key string) (string, error) {
	vals, err := url.ParseQuery(string(body))
	if err != nil {
		return "", fmt.Errorf("解析表单失败: %w", err)
	}
	if v := vals.Get(key); v != "" {
		return v, nil
	}
	return "", fmt.Errorf("表单字段 %q 为空", key)
}
