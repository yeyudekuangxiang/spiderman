package scraper

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// RulesPath 返回规则文件路径:<用户配置目录>/spiderman/rules.json。
func RulesPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "spiderman", "rules.json"), nil
}

// LoadRules 读取规则文件;文件不存在时返回内置默认规则(含一条长泰示例)。
func LoadRules() ([]Rule, error) {
	p, err := RulesPath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return DefaultRules(), nil
	}
	if err != nil {
		return nil, err
	}
	var rules []Rule
	if err := json.Unmarshal(b, &rules); err != nil {
		return nil, fmt.Errorf("解析规则文件失败: %w", err)
	}
	for i := range rules {
		rules[i].Migrate() // 升级早期单值格式
	}
	return rules, nil
}

// SaveRules 把规则原子写回文件。
func SaveRules(rules []Rule) error {
	p, err := RulesPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(rules, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// DefaultRules 首次运行的内置规则:一条长泰(chamshare)示例,
// 从每个已登录请求的 X-App-Token 请求头抓 token。webhook 待用户填。
func DefaultRules() []Rule {
	return []Rule{{
		ID:      "changtai",
		Name:    "长泰",
		Domain:  "api.crm.chamshare.cn",
		Fields:  []Field{{Name: "token", Source: SourceRequestHeader, Key: "X-App-Token"}},
		Enabled: true,
	}}
}
