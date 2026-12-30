package scraper

import (
	"bytes"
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

func jsonVal(body []byte, key string) (string, bool) {
	if len(body) == 0 {
		return "", false
	}
	res := gjson.GetBytes(body, normalizeJSONPath(key))
	if !res.Exists() {
		return "", false
	}
	return res.String(), true
}

func formVal(body []byte, key string) (string, bool) {
	vals, err := url.ParseQuery(string(body))
	if err != nil {
		return "", false
	}
	v := vals.Get(key)
	return v, v != ""
}

// evalCtx 承载一次命中判断/取值所需的请求、响应及其已读出的体。
type evalCtx struct {
	req      *http.Request
	reqBody  []byte
	resp     *http.Response
	respBody []byte
}

// extract 按来源和 key 取值;取不到或为空返回 ok=false。
// 来源为 const 时不看流量,key 本身就是值,原样返回。
func (c evalCtx) extract(src Source, key string) (string, bool) {
	switch src {
	case SourceConst:
		return key, key != ""
	case SourceRequestHeader:
		if c.req == nil {
			return "", false
		}
		v := c.req.Header.Get(key)
		return v, v != ""
	case SourceRequestJSON:
		return jsonVal(c.reqBody, key)
	case SourceRequestForm:
		return formVal(c.reqBody, key)
	case SourceResponseJSON:
		return jsonVal(c.respBody, key)
	case SourceResponseHeader:
		if c.resp == nil {
			return "", false
		}
		v := c.resp.Header.Get(key)
		return v, v != ""
	}
	return "", false
}
