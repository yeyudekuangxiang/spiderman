// Package scraper 实现"按规则从代理流量里抓取值并回传 webhook"的核心逻辑。
// 不依赖 Wails,可独立编译与测试;桌面端通过一个薄服务层包装它。
package scraper

import "time"

// Source 指定从流量的哪个位置取值。
type Source string

const (
	SourceRequestHeader  Source = "request.header"  // key = 请求头名,如 X-App-Token
	SourceRequestJSON    Source = "request.json"    // key = 请求体 JSON 路径,如 data.list[0].token
	SourceRequestForm    Source = "request.form"    // key = 请求表单字段名
	SourceResponseJSON   Source = "response.json"   // key = 响应体 JSON 路径
	SourceResponseHeader Source = "response.header" // key = 响应头名
	SourceConst          Source = "const"           // 不从流量取值,key 就是值本身,原样回传
)

// needsResponse 该来源是否要等到响应阶段才能取到值。
func (s Source) needsResponse() bool {
	return s == SourceResponseJSON || s == SourceResponseHeader
}

// Field 一个要抓取并回传的值。Name 是回传给 webhook 时 values 里用的键名。
// Primary 决定去重方式(见字段注释)。Source 为 const 时不查流量,Key 里填的内容就是
// 要原样回传的值。AllowEmpty 为 true 时,该字段取不到/为空也不算失败,会以空串
// 回传(默认 false:任一字段为空则整条规则不命中)。
type Field struct {
	Name       string `json:"name"`
	Source     Source `json:"source"`
	Key        string `json:"key"`
	AllowEmpty bool   `json:"allowEmpty"`
	// Primary 把该字段设为"主值",用它的值做去重:值不变就不重复回传。
	// 一条规则最多一个主值;若没有任何字段设为主值,则每次命中都回传(不去重)。
	Primary bool `json:"primary"`
}

// Condition 命中判断:在 Source/Key 处取出的值必须等于 Equals,规则才算命中。
// 用于区分"同一套后端、不同小程序"的流量。Name 可选,填了则该值也会回传。
type Condition struct {
	Name   string `json:"name,omitempty"`
	Source Source `json:"source"`
	Key    string `json:"key"`
	Equals string `json:"equals"`
}

// Rule 一条抓取规则:匹配哪些请求、从中取哪些值、抓到后发到哪里。
type Rule struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Domain     string      `json:"domain"`           // 必填,精确匹配 host(忽略端口、大小写)
	Path       string      `json:"path,omitempty"`   // 可选,精确匹配 URL path(忽略 query/fragment);空=只匹配域名
	Method     string      `json:"method,omitempty"` // 可选,如 GET/POST;空=任意
	Conditions []Condition `json:"conditions,omitempty"`
	Fields     []Field     `json:"fields"`            // 至少一条;非空字段都取到且组合有变化才回传(允许为空的字段除外)
	Webhook    string      `json:"webhook,omitempty"` // 命中后回传地址;空=只在界面提示
	Enabled    bool        `json:"enabled"`

	// 以下为早期单值格式字段,仅用于从旧 rules.json 迁移,迁移后清空。
	Source Source `json:"source,omitempty"`
	Key    string `json:"key,omitempty"`
}

// Migrate 把早期的单值格式(Source/Key)升级为 Fields(一条名为 token 的字段)。
func (r *Rule) Migrate() {
	if len(r.Fields) == 0 && r.Key != "" {
		src := r.Source
		if src == "" {
			src = SourceRequestHeader
		}
		r.Fields = []Field{{Name: "token", Source: src, Key: r.Key}}
	}
	r.Source, r.Key = "", ""
}

// CaptureEvent 抓到一次(一组值)时产生的事件,推送给前端展示。
type CaptureEvent struct {
	RuleID     string            `json:"ruleId"`
	RuleName   string            `json:"ruleName"`
	Domain     string            `json:"domain"`
	Values     map[string]string `json:"values"` // 所有抓到的值(含填了名称的条件值)
	URL        string            `json:"url"`
	Method     string            `json:"method"`
	Detail     string            `json:"detail"`
	CapturedAt time.Time         `json:"capturedAt"`
	Webhook    string            `json:"webhook,omitempty"`
	WebhookOK  bool              `json:"webhookOk"`
	WebhookErr string            `json:"webhookErr,omitempty"`
}
