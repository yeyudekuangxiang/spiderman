package scraper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// webhookPayload 回传给签到服务的内容。values 含所有抓到的值(字段 + 参与判断的
// 条件值);token 是其中名为 token 的主值,单列一份方便接收端直接用。
type webhookPayload struct {
	Rule       string            `json:"rule"`
	URL        string            `json:"url"`
	CapturedAt time.Time         `json:"capturedAt"`
	Token      string            `json:"token,omitempty"`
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
