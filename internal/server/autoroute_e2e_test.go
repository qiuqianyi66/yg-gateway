// autoroute_e2e_test.go 验证 auto 真的改变了发往上游的 model 字段，
// 而不只是 pickAutoModel 的纯函数返回值。
package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"yg-gateway/internal/auth"
	"yg-gateway/internal/upstream"
)

// captureChatModel 返回一个假上游，记录每次 POST 请求体里的 model 字段。
func captureChatModel(t *testing.T, got *[]string) *upstream.Client {
	t.Helper()
	var mu sync.Mutex
	return &upstream.Client{
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodPost && r.Body != nil {
				raw, _ := io.ReadAll(r.Body)
				var m map[string]any
				if json.Unmarshal(raw, &m) == nil {
					if s, ok := m["model"].(string); ok {
						mu.Lock()
						*got = append(*got, s)
						mu.Unlock()
					}
				}
			}
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sseOK)),
			}, nil
		})},
		ChatBaseCN:    "https://fake.example",
		BillingBaseCN: "https://fake.example",
	}
}

func postChat(t *testing.T, h *Handler, body string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)))
	if rec.Code >= 400 {
		t.Fatalf("chat 失败 code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAutoRouteRewritesUpstreamModel(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			// 2026-12-02 修正：工具密集型不再升档。DSH 是 coding agent，
			// 必然声明 3+ tools；旧规则会把它 100% 推到 glm-5.3（×6.3 成本）。
			name: "三个工具仍走默认档",
			body: `{"model":"cn:auto","stream":false,"messages":[{"role":"user","content":"hi"}],` +
				`"tools":[{"type":"function","function":{"name":"read","parameters":{}}},` +
				`{"type":"function","function":{"name":"write","parameters":{}}},` +
				`{"type":"function","function":{"name":"bash","parameters":{}}}]}`,
			want: "deepseek-v4.1-flash",
		},
		{
			name: "极端长上下文升档",
			body: `{"model":"cn:auto","stream":false,"messages":[{"role":"user","content":"` +
				strings.Repeat("x", 3*1024*1024+1024) + `"}]}`,
			want: "glm-5.3",
		},
		{
			name: "普通对话走默认档",
			body: `{"model":"cn:auto","stream":false,"messages":[{"role":"user","content":"hi"}]}`,
			want: "deepseek-v4.1-flash",
		},
		{
			name: "裸 auto 也认",
			body: `{"model":"auto","stream":false,"messages":[{"role":"user","content":"hi"}]}`,
			want: "deepseek-v4.1-flash",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			h := NewHandler(Config{
				Pool:     testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at1", ExpiresAt: 9999999999}),
				Upstream: captureChatModel(t, &got),
			})
			postChat(t, h, c.body)
			if len(got) == 0 {
				t.Fatal("上游没收到任何 POST 请求体")
			}
			if got[0] != c.want {
				t.Fatalf("上游 model = %q, want %q（全量：%v）", got[0], c.want, got)
			}
		})
	}
}

// 非 auto 的模型不能被路由改掉——否则等于把显式选择也接管了。
func TestAutoRouteLeavesExplicitModelAlone(t *testing.T) {
	var got []string
	h := NewHandler(Config{
		Pool:     testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at1", ExpiresAt: 9999999999}),
		Upstream: captureChatModel(t, &got),
	})
	postChat(t, h, `{"model":"cn:glm-5.4","stream":false,"messages":[{"role":"user","content":"hi"}]}`)
	if len(got) == 0 {
		t.Fatal("上游没收到请求")
	}
	if got[0] != "glm-5.4" {
		t.Fatalf("显式模型被改写：上游收到 %q", got[0])
	}
}
