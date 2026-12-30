package scraper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// webhookPayload 回传给签到服务的内容。签到服务用"带密钥的地址"本身识别账户,
// 所以这里只带 token 和少量上下文。
type webhookPayload struct {
	Token      string    `json:"token"`
	Rule       string    `json:"rule"`
	Source     Source    `json:"source"`
	URL        string    `json:"url"`
	CapturedAt time.Time `json:"capturedAt"`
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
