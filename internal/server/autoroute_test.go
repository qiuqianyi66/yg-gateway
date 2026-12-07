// autoroute_test.go auto 路由的确定性契约：只按形态选档，不猜难度。
package server

import (
	"strings"
	"testing"

	"yg-gateway/internal/session"
)

func viewOf(t *testing.T, body string) *session.RequestView {
	t.Helper()
	v, ok := session.ParseRequestView([]byte(body))
	if !ok {
		t.Fatalf("ParseRequestView 失败：%s", body)
	}
	return &v
}

// TestPickAutoModel 锁定 2026-12-02 修正后的规则：
// 默认一律 deepseek-v4.1-flash，只有极端长上下文才升 glm-5.3。
func TestPickAutoModel(t *testing.T) {
	plain := `{"model":"cn:auto","messages":[{"role":"user","content":"hi"}]}`
	fence := "\x60\x60\x60"
	codeBody := `{"model":"cn:auto","messages":[{"role":"user","content":"fix this: ` + fence + `go func main(){} ` + fence + `"}]}`
	longBody := `{"model":"cn:auto","messages":[{"role":"user","content":"` + strings.Repeat("x", autoLongContextBytes+1) + `"}]}`

	cases := []struct {
		name string
		body string
		want string
	}{
		{"代码块不升档", codeBody, "deepseek-v4.1-flash"},
		{"普通请求", plain, "deepseek-v4.1-flash"},
		{"极端长上下文升档", longBody, "glm-5.3"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := pickAutoModel(viewOf(t, c.body))
			if got != c.want {
				t.Fatalf("pickAutoModel = %q, want %q", got, c.want)
			}
		})
	}
}

// TestPickAutoModelIgnoresTools 证明工具数量不再影响决策。
// DSH 是 coding agent，必然声明 3+ tools；旧规则会把它 100% 推到 glm-5.3（×6.3 成本）。
func TestPickAutoModelIgnoresTools(t *testing.T) {
	body := `{"model":"cn:auto","messages":[{"role":"user","content":"hi"}],` +
		`"tools":[{"type":"function","function":{"name":"read","parameters":{}}},` +
		`{"type":"function","function":{"name":"write","parameters":{}}},` +
		`{"type":"function","function":{"name":"bash","parameters":{}}},` +
		`{"type":"function","function":{"name":"grep","parameters":{}}}]}`
	if got := pickAutoModel(viewOf(t, body)); got != "deepseek-v4.1-flash" {
		t.Fatalf("4 个工具仍应走默认档，got %q", got)
	}
}

// TestAutoLongContextThreshold 钉住阈值本身：
// 它必须远大于 DSH 实测的 P99（54.8 万 token ≈ 1.4 MiB），
// 否则 DSH 的每个请求都会被误判成"极端长上下文"而升到 glm-5.3（成本 ×6.3）。
func TestAutoLongContextThreshold(t *testing.T) {
	const dshP99ApproxBytes = 1400 * 1024 // 54.8 万 token × 2.5 B/token ≈ 1.34 MiB
	if autoLongContextBytes <= dshP99ApproxBytes {
		t.Fatalf("阈值 %d 已经贴近 DSH P99（≈%d），会让正常请求升档", autoLongContextBytes, dshP99ApproxBytes)
	}
	if autoLongContextBytes < 2*1024*1024 {
		t.Fatalf("阈值 %d 低于 2 MiB，过于敏感", autoLongContextBytes)
	}
}

// 边界：远小于阈值留默认档，超过阈值才升。
func TestAutoLongContextBoundary(t *testing.T) {
	n := autoLongContextBytes
	atLimit := `{"model":"cn:auto","messages":[{"role":"user","content":"` + strings.Repeat("x", n) + `"}]}`
	if got := pickAutoModel(viewOf(t, atLimit)); got != "glm-5.3" {
		// 信封让总字节 > n，必然升档；断言"不会因舍入掉回 flash"。
		t.Fatalf("超过阈值必须升档，got %q", got)
	}
	small := `{"model":"cn:auto","messages":[{"role":"user","content":"` + strings.Repeat("x", n/2) + `"}]}`
	if got := pickAutoModel(viewOf(t, small)); got != "deepseek-v4.1-flash" {
		t.Fatalf("远小于阈值必须留默认档，got %q", got)
	}
}

// TestContextBytesIncludesSystemAndTools 钉住三段口径。
// 只算 messages 会低估：DSH 的 tools 定义本身可达几十 KB，阈值宽度会被吃掉，
// 让"3 MiB 对应 P99 一倍余量"的换算失真（2026-12-02 复核发现）。
func TestContextBytesIncludesSystemAndTools(t *testing.T) {
	const msg = `"messages":[{"role":"user","content":"` + "xxx" + `"}]`
	base := `{"model":"cn:auto",` + msg + `}`
	withSystem := `{"model":"cn:auto","system":"SYS-MARKER",` + msg + `}`
	withTools := `{"model":"cn:auto",` + msg + `,"tools":[{"type":"function","function":{"name":"read","parameters":{}}}]}`

	a := contextBytes(viewOf(t, base))
	b := contextBytes(viewOf(t, withSystem))
	c := contextBytes(viewOf(t, withTools))
	if b <= a {
		t.Fatalf("contextBytes 未计入 system：base=%d withSystem=%d", a, b)
	}
	if c <= a {
		t.Fatalf("contextBytes 未计入 tools：base=%d withTools=%d", a, c)
	}
}

// 哨兵名是路由协议的一部分，改动必须显式。
func TestAutoModelConstant(t *testing.T) {
	if AutoModel != "auto" {
		t.Fatalf("哨兵名被改动：%q", AutoModel)
	}
}
