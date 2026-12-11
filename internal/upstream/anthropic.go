package upstream

import (
	"context"
	"io"
	"net/http"
	"strings"
)

// AnthropicEndpoint Anthropic Messages 协议出站端点（F7）。
//
// 与 OpenAICompatEndpoint 同定位：只收敛「URL 拼装 + 鉴权头 + Accept 透传」，
// server 层只做协议翻译与编排，不持有 HTTP 客户端（R6 出站收口）。
type AnthropicEndpoint struct {
	BaseURL string
	APIKey  string
}

// MessagesURL 返回 /v1/messages 完整 URL。base_url 支持三种写法：
//   - https://api.anthropic.com       → /v1/messages
//   - https://host/v1                 → /v1/messages
//   - https://host/v1/messages 或 .../anthropic → 原样 / 补 /v1/messages
func (e AnthropicEndpoint) MessagesURL() string {
	b := strings.TrimRight(strings.TrimSpace(e.BaseURL), "/")
	switch {
	case strings.HasSuffix(b, "/messages"):
		return b
	case strings.HasSuffix(b, "/v1"):
		return b + "/messages"
	case strings.HasSuffix(b, "/anthropic"):
		return b + "/v1/messages"
	default:
		return b + "/v1/messages"
	}
}

// NewMessagesRequest 按 Anthropic 规范组装请求：x-api-key + anthropic-version。
// 同时带 Bearer（兼容只认 Authorization 的中转站；官方会忽略它）。
func (e AnthropicEndpoint) NewMessagesRequest(ctx context.Context, body io.Reader, accept string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.MessagesURL(), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", e.APIKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("Authorization", "Bearer "+e.APIKey)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req, nil
}

// Do 发起一次 /v1/messages 请求（超时由调用方 ctx 控制）。
func (e AnthropicEndpoint) Do(ctx context.Context, body io.Reader, accept string) (*http.Response, error) {
	req, err := e.NewMessagesRequest(ctx, body, accept)
	if err != nil {
		return nil, err
	}
	return http.DefaultClient.Do(req)
}
