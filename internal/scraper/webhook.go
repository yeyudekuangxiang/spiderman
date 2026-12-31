package scraper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// webhookPayload 回传给接收端的内容。抓到的值全部放在 values 里(规则的取值字段 +
// 填了名称的条件值),键名就是规则里配置的名称,不再额外把某个字段提到顶层当"主值"。
type webhookPayload struct {
	Rule       string            `json:"rule"`
	URL        string            `json:"url"`
	CapturedAt time.Time         `json:"capturedAt"`
	Values     map[string]string `json:"values"`
}

// sendWebhook 向 url POST 一个带 token 的 JSON。非 2xx 视为失败。
func sendWebhook(ctx context.Context, client *http.Client, url string, p webhookPayload) error {
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook 返回状态码 %d", resp.StatusCode)
	}
	return nil
}
