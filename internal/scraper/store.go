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

// LoadRules 读取规则文件;文件不存在时返回默认规则(空集)。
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
	if err := ensureSecureDir(filepath.Dir(p)); err != nil {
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

// DefaultRules 首次运行时的规则集:空。
// 不预置任何示例规则——规则里的域名和 webhook 都和具体使用场景强绑定,
// 预置一条反而会误导、甚至让人把值发到不相干的地址。界面上引导新建即可。
func DefaultRules() []Rule { return nil }
