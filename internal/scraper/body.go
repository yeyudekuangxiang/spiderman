package scraper

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"io"
	"net/http"
	"strings"
)

// maxExtractBody 为取值而缓存的单个请求/响应体上限。
// 超过这个大小就不再缓存、也不取值,直接转发——否则一次大文件下载会把整个
// 响应读进内存。token 之类的 JSON 远小于这个值。
const maxExtractBody = 8 << 20 // 8 MiB

// readCapped 最多读出 limit 字节用于取值,并保证 body 仍可被完整转发。
// 返回 truncated=true 表示超过上限:此时不返回内容(调用方应跳过取值),
// 但 body 已复位成「已读部分 + 剩余流」,转发不受影响。
func readCapped(rc *io.ReadCloser, limit int64) (body []byte, truncated bool) {
	if rc == nil || *rc == nil {
		return nil, false
	}
	orig := *rc
	// 多读 1 字节用来判断是否超限。
	buf, err := io.ReadAll(io.LimitReader(orig, limit+1))
	if err != nil {
		// 读失败时尽力把已读内容接回去,交给上游/客户端自己报错。
		*rc = readCloser{io.MultiReader(bytes.NewReader(buf), orig), orig}
		return nil, true
	}
	if int64(len(buf)) > limit {
		*rc = readCloser{io.MultiReader(bytes.NewReader(buf), orig), orig}
		return nil, true
	}
	_ = orig.Close()
	*rc = io.NopCloser(bytes.NewReader(buf))
	return buf, false
}

// readCloser 把一个 Reader 和原始 Closer 组合起来,避免提前关闭底层连接。
type readCloser struct {
	io.Reader
	io.Closer
}

// decodeBody 按 Content-Encoding 解压出用于取值的内容。
// 只解压一份副本给取值用,转发给客户端的 body 保持原样(客户端自己会解压)。
// 无法识别的编码(如 br)原样返回,取值时自然就匹配不到。
func decodeBody(h http.Header, body []byte) []byte {
	if len(body) == 0 {
		return body
	}
	switch strings.ToLower(strings.TrimSpace(h.Get("Content-Encoding"))) {
	case "gzip":
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return body
		}
		defer zr.Close()
		out, err := io.ReadAll(io.LimitReader(zr, maxExtractBody))
		if err != nil || len(out) == 0 {
			return body
		}
		return out
	case "deflate":
		fr := flate.NewReader(bytes.NewReader(body))
		defer fr.Close()
		out, err := io.ReadAll(io.LimitReader(fr, maxExtractBody))
		if err != nil || len(out) == 0 {
			return body
		}
		return out
	}
	return body
}
