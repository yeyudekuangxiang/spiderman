// Package scraper 实现"按规则从代理流量里抓取 token 并回传 webhook"的核心逻辑。
// 不依赖 Wails,可独立编译与测试;桌面端通过一个薄服务层包装它。
package scraper

import "time"

// Source 指定从流量的哪个位置取 token。
type Source string

const (
	SourceRequestHeader  Source = "request.header"  // key = 请求头名,如 X-App-Token
	SourceRequestJSON    Source = "request.json"    // key = 请求体 JSON 路径,如 data.list[0].token
	SourceRequestForm    Source = "request.form"    // key = 请求表单字段名
	SourceResponseJSON   Source = "response.json"   // key = 响应体 JSON 路径
	SourceResponseHeader Source = "response.header" // key = 响应头名
)

// isRequestSource 该来源是否从请求取值(否则从响应取值)。
func (s Source) isRequestSource() bool {
	return s == SourceRequestHeader || s == SourceRequestJSON || s == SourceRequestForm
}

// Rule 一条抓取规则,通常对应签到服务里的一个账户。
type Rule struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Domain  string `json:"domain"`            // 必填,精确匹配 host(忽略端口、大小写)
	Path    string `json:"path,omitempty"`    // 可选,精确匹配 URL path(忽略 query 与 fragment);空=只匹配域名
	Method  string `json:"method,omitempty"`  // 可选,如 GET/POST;空=任意方法
	Source  Source `json:"source"`            // 取值位置
	Key     string `json:"key"`               // 请求头/响应头名、JSON 路径或表单字段名
	Webhook string `json:"webhook,omitempty"` // 命中后回传的地址;空=只在界面提示,不回传
	Enabled bool   `json:"enabled"`
}

// CaptureEvent 抓到一个 token 时产生的事件,推送给前端展示。
type CaptureEvent struct {
	RuleID     string    `json:"ruleId"`
	RuleName   string    `json:"ruleName"`
	Domain     string    `json:"domain"`
	Source     Source    `json:"source"`
	Key        string    `json:"key"`
	Token      string    `json:"token"`
	URL        string    `json:"url"`
	Method     string    `json:"method"`
	Detail     string    `json:"detail"` // 命中请求(及响应)的全文,供界面查看
	CapturedAt time.Time `json:"capturedAt"`
	Webhook    string    `json:"webhook,omitempty"`
	WebhookOK  bool      `json:"webhookOk"`
	WebhookErr string    `json:"webhookErr,omitempty"`
}
