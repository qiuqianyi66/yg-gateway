// modeltier_test.go 档位建议的纯函数契约：前缀容错、不含自身、未知不猜。
package server

import (
	"strings"
	"testing"

	"yg-gateway/internal/pool"
)

func TestSuggestModelFallback(t *testing.T) {
	cases := []struct {
		name    string
		blocked string
		want    []string
	}{
		{"带前缀命中强推理组", "cn:glm-5.3", []string{"cn:kimi-k3.1-pro", "cn:kimi-k3-1"}},
		{"裸名等价", "glm-5.3", []string{"cn:kimi-k3.1-pro", "cn:kimi-k3-1"}},
		{"代码组", "cn:deepseek-v4.1-flash", []string{"cn:glm-5.4"}},
		{"轻量组不含自己", "cn:glm-5.3-flash", []string{"cn:hy4flash-free"}},
		{"未知模型不猜", "cn:not-a-model", nil},
		{"空串", "", nil},
		{"只有前缀", "cn:", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := SuggestModelFallback(c.blocked)
			if len(got) != len(c.want) {
				t.Fatalf("SuggestModelFallback(%q) = %v, want %v", c.blocked, got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("SuggestModelFallback(%q)[%d] = %q, want %q", c.blocked, i, got[i], c.want[i])
				}
			}
		})
	}
}

// 组内排序必须与矩阵实测一致：第一个建议是得分最高的那个。
func TestSuggestModelFallbackOrder(t *testing.T) {
	got := SuggestModelFallback("cn:kimi-k3.1-pro")
	if len(got) == 0 || got[0] != "cn:glm-5.3" {
		t.Fatalf("强推理组首选应为 glm-5.3（10/10），实际 %v", got)
	}
}

// 建议值必须自带 cn: 前缀，且不含被阻塞的模型本身。
func TestSuggestModelFallbackShape(t *testing.T) {
	for _, m := range []string{"cn:glm-5.3", "cn:deepseek-v4.1-flash", "cn:glm-5.3-flash"} {
		for _, alt := range SuggestModelFallback(m) {
			if !strings.HasPrefix(alt, "cn:") {
				t.Errorf("%q 的建议 %q 缺 cn: 前缀", m, alt)
			}
			if alt == m {
				t.Errorf("%q 的建议里包含了自己", m)
			}
		}
	}
}

// 端到端：模型级阻塞时，finalErrorOf 的 gateway_hint 必须带上同档位建议。
// 这是本改动的唯一用户可见出口——不验它等于没验。
func TestFinalErrorOfCarriesTierSuggestion(t *testing.T) {
	h := &Handler{}
	status, code, _, hint := h.finalErrorOf(
		nil,
		pool.ModelBlockStatus{Blocked: true, Count: 1, Reason: "11102 model not available"},
		false, nil, "kimi-k3.1-pro", false,
	)
	if status != 400 || code != "model_unavailable" {
		t.Fatalf("阻塞分支应 400/model_unavailable，实际 %d/%s", status, code)
	}
	if !strings.Contains(hint, "; try: ") {
		t.Fatalf("hint 缺同档位建议：%q", hint)
	}
	if !strings.Contains(hint, "cn:glm-5.3") {
		t.Fatalf("hint 未给出强推理组首选 glm-5.3：%q", hint)
	}
	// 建议不能把被阻塞的模型自己列回去。
	if strings.Contains(hint, "try: cn:kimi-k3.1-pro") {
		t.Fatalf("hint 把被阻塞模型列成了建议：%q", hint)
	}
}

// 未知模型不得编造建议（四态：不知道就是不知道）。
func TestFinalErrorOfNoSuggestionForUnknownModel(t *testing.T) {
	h := &Handler{}
	_, _, _, hint := h.finalErrorOf(
		nil,
		pool.ModelBlockStatus{Blocked: true, Count: 1},
		false, nil, "not-a-model", false,
	)
	if strings.Contains(hint, "; try: ") {
		t.Fatalf("未知模型不应给建议：%q", hint)
	}
}
