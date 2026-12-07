package main

import "testing"

func TestNormalizeProvidersEmpty(t *testing.T) {
	if _, err := ParseConfig([]byte(`{}`)); err != nil {
		t.Fatalf("空 providers 应零回归：%v", err)
	}
}

func TestNormalizeProvidersValidArk(t *testing.T) {
	raw := `{"providers":[{"id":"ark","kind":"ark","quota":"metered","base_url":"https://ark.cn-beijing.volces.com/api/v3","models":["doubao-seed-2-1-pro"],"enabled":true}]}`
	c, err := ParseConfig([]byte(raw))
	if err != nil {
		t.Fatalf("合法 ark 配置应通过：%v", err)
	}
	if len(c.Providers) != 1 || c.Providers[0].ID != "ark" || !c.Providers[0].Enabled {
		t.Errorf("Providers 解析/保留错误: %+v", c.Providers)
	}
}

// TestNormalizeProvidersArkPreset ark preset 展开：id/kind/quota/base_url/models
// 全部从 preset 填充，用户只写 preset + api_key 即可。
func TestNormalizeProvidersArkPreset(t *testing.T) {
	raw := `{"providers":[{"preset":"ark","api_key":"sk-fake","enabled":true}]}`
	c, err := ParseConfig([]byte(raw))
	if err != nil {
		t.Fatalf("ark preset 应通过：%v", err)
	}
	p := c.Providers[0]
	if p.ID != "ark" || p.Kind != "ark" || p.Quota != "metered" {
		t.Fatalf("preset 展开错误: %+v", p)
	}
	if p.BaseURL != "https://ark.cn-beijing.volces.com/api/v3" {
		t.Fatalf("base_url=%s", p.BaseURL)
	}
	if len(p.Models) == 0 {
		t.Fatal("models 应从 preset 填充")
	}
	if p.APIKey != "sk-fake" {
		t.Fatalf("api_key 应保留显式值")
	}
}

// TestNormalizeProvidersArkPresetOverride Coding Plan 用户显式覆盖 base_url。
func TestNormalizeProvidersArkPresetOverride(t *testing.T) {
	raw := `{"providers":[{"preset":"ark","base_url":"https://ark.cn-beijing.volces.com/api/coding/v3","api_key":"sk-fake","enabled":true}]}`
	c, err := ParseConfig([]byte(raw))
	if err != nil {
		t.Fatalf("覆盖 base_url 应通过：%v", err)
	}
	if c.Providers[0].BaseURL != "https://ark.cn-beijing.volces.com/api/coding/v3" {
		t.Fatalf("显式 base_url 应优先：%s", c.Providers[0].BaseURL)
	}
}

func TestNormalizeProvidersInvalidKind(t *testing.T) {
	raw := `{"providers":[{"id":"p1","kind":"bogus","quota":"metered","base_url":"https://x","enabled":true}]}`
	if _, err := ParseConfig([]byte(raw)); err == nil {
		t.Error("启用条目 kind 非法应报错（fail fast，不静默禁用）")
	}
}

func TestNormalizeProvidersCreditsQuotaRejected(t *testing.T) {
	raw := `{"providers":[{"id":"p1","kind":"ark","quota":"credits","base_url":"https://x","enabled":true}]}`
	if _, err := ParseConfig([]byte(raw)); err == nil {
		t.Error("quota=credits 应被拒绝（credits 是 CodeBuddy 专属，不搬家）")
	}
}

func TestNormalizeProvidersDisabledSkipsValidation(t *testing.T) {
	raw := `{"providers":[{"id":"p1","kind":"bogus","quota":"bogus","enabled":false}]}`
	if _, err := ParseConfig([]byte(raw)); err != nil {
		t.Errorf("未启用条目应跳过 kind/quota 校验（占位不生效）：%v", err)
	}
}

func TestNormalizeProvidersRejectsCodeBuddy(t *testing.T) {
	raw := `{"providers":[{"id":"codebuddy","kind":"ark","quota":"metered","base_url":"https://x","enabled":true}]}`
	if _, err := ParseConfig([]byte(raw)); err == nil {
		t.Error("codebuddy 是内置默认，不可重定义")
	}
}

func TestNormalizeProvidersDuplicateID(t *testing.T) {
	raw := `{"providers":[{"id":"ark","kind":"ark","quota":"metered","base_url":"https://x","enabled":true},{"id":"ark","kind":"ark","quota":"metered","base_url":"https://y","enabled":true}]}`
	if _, err := ParseConfig([]byte(raw)); err == nil {
		t.Error("重复 id 应报错")
	}
}

func TestNormalizeProvidersMissingBaseURL(t *testing.T) {
	raw := `{"providers":[{"id":"ark","kind":"ark","quota":"metered","enabled":true}]}`
	if _, err := ParseConfig([]byte(raw)); err == nil {
		t.Error("启用条目缺 base_url 应报错")
	}
}

func TestNormalizeProvidersPresetCerebras(t *testing.T) {
	raw := `{"providers":[{"preset":"cerebras","api_key":"sk-test","enabled":true}]}`
	c, err := ParseConfig([]byte(raw))
	if err != nil {
		t.Fatalf("cerebras preset 应通过：%v", err)
	}
	p := c.Providers[0]
	if p.ID != "cerebras" || p.Kind != "openai_compat" || p.Quota != "metered" {
		t.Fatalf("preset 字段未展开: %+v", p)
	}
	if p.BaseURL != "https://api.cerebras.ai/v1" || len(p.Models) != 2 {
		t.Fatalf("preset base/models 未展开: %+v", p)
	}
	// 显式覆盖优先于 preset。
	c2, err := ParseConfig([]byte(`{"providers":[{"preset":"cerebras","base_url":"https://proxy.local/v1","models":["custom"],"enabled":true}]}`))
	if err != nil {
		t.Fatalf("preset 覆盖应通过：%v", err)
	}
	if c2.Providers[0].BaseURL != "https://proxy.local/v1" || len(c2.Providers[0].Models) != 1 {
		t.Errorf("显式字段应覆盖 preset: %+v", c2.Providers[0])
	}
}

// TestNormalizeProvidersFreePresets 免费额度三家（qiniu / xfyun / zhipu）走的是
// 现有 preset 展开路径：只给 preset + api_key 就必须能把 id/kind/quota/base/models 填全，
// 否则「白嫖」在第一跳（配置解析）就断了。
func TestNormalizeProvidersFreePresets(t *testing.T) {
	want := map[string]struct {
		base   string
		models int
	}{
		"qiniu":    {"https://api.qnaigc.com/v1", 4},
		"xfyun":    {"https://maas-api.cn-huabei-1.xf-yun.com/v2", 1},
		"zhipu":    {"https://open.bigmodel.cn/api/paas/v4", 2},
		"tokenhub": {"https://tokenhub.tencentmaas.com/v1", 1},
		"bailian":  {"https://dashscope.aliyuncs.com/compatible-mode/v1", 2},
	}
	for id, w := range want {
		raw := `{"providers":[{"preset":"` + id + `","api_key":"sk-test","enabled":true}]}`
		c, err := ParseConfig([]byte(raw))
		if err != nil {
			t.Fatalf("%s preset 应通过：%v", id, err)
		}
		p := c.Providers[0]
		if p.ID != id || p.Kind != "openai_compat" || p.Quota != "metered" {
			t.Errorf("%s 字段未展开: %+v", id, p)
		}
		if p.BaseURL != w.base || len(p.Models) != w.models {
			t.Errorf("%s base/models = %q/%v want %q/%d", id, p.BaseURL, p.Models, w.base, w.models)
		}
		if p.APIKey != "sk-test" {
			t.Errorf("%s 凭证应只来自配置: %q", id, p.APIKey)
		}
	}
	// 同一 preset 配两条 → 同一个 ID 冲突，必须 fail fast（否则选号会打错 key）。
	dup := `{"providers":[{"preset":"qiniu","enabled":true},{"preset":"qiniu","enabled":true}]}`
	if _, err := ParseConfig([]byte(dup)); err == nil {
		t.Error("重复 preset 应因 id 冲突报错")
	}
}

func TestNormalizeProvidersUnknownPreset(t *testing.T) {
	raw := `{"providers":[{"preset":"nope","enabled":false}]}`
	if _, err := ParseConfig([]byte(raw)); err == nil {
		t.Error("未知 preset 应 fail fast（即使未启用）")
	}
}
