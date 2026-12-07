// provider_ark_test.go ark preset 的静态契约：base_url 必须指向按量入口，
// 模型名单非空且字段完整（防手滑写成 Coding Plan 入口导致额外扣费）。
package provider

import (
	"strings"
	"testing"
)

func TestArkPreset(t *testing.T) {
	p, ok := LookupPreset("ark")
	if !ok {
		t.Fatal("ark preset 必须存在")
	}
	if p.Kind != KindArk {
		t.Fatalf("kind=%s", p.Kind)
	}
	if p.Quota != QuotaMetered {
		t.Fatalf("quota=%s（方舟是按量/订阅，不是积分批次）", p.Quota)
	}
	if p.BaseURL != "https://ark.cn-beijing.volces.com/api/v3" {
		t.Fatalf("base_url=%s（默认按量入口）", p.BaseURL)
	}
	if len(p.Models) == 0 {
		t.Fatal("models 不能为空（空 = 不参与白名单路由，请求无法选中 ark）")
	}
	if !strings.Contains(p.Notes, "/api/coding/v3") {
		t.Fatal("notes 必须写明 Coding Plan 的 base_url 差异（用错会额外扣费）")
	}
}

// TestArkPresetCopyIsolated 查表返回副本，调用方改 Models 不影响全局表。
func TestArkPresetCopyIsolated(t *testing.T) {
	p, _ := LookupPreset("ark")
	if len(p.Models) == 0 {
		t.Fatal("models 空")
	}
	p.Models[0] = "tampered"
	again, _ := LookupPreset("ark")
	if again.Models[0] == "tampered" {
		t.Fatal("preset 副本被污染")
	}
}
