package upstream

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAnthropicEndpointMessagesURL(t *testing.T) {
	cases := map[string]string{
		"https://api.anthropic.com":          "https://api.anthropic.com/v1/messages",
		"https://api.anthropic.com/":         "https://api.anthropic.com/v1/messages",
		"https://host/v1":                    "https://host/v1/messages",
		"https://host/v1/messages":           "https://host/v1/messages",
		"https://maas.example.com/anthropic": "https://maas.example.com/anthropic/v1/messages",
	}
	for in, want := range cases {
		if got := (AnthropicEndpoint{BaseURL: in}).MessagesURL(); got != want {
			t.Errorf("MessagesURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAnthropicEndpointNewMessagesRequest(t *testing.T) {
	ep := AnthropicEndpoint{BaseURL: "https://api.anthropic.com", APIKey: "sk-ant"}
	req, err := ep.NewMessagesRequest(context.Background(), strings.NewReader(`{}`), "text/event-stream")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if req.URL.String() != "https://api.anthropic.com/v1/messages" {
		t.Fatalf("url=%s", req.URL)
	}
	if req.Header.Get("x-api-key") != "sk-ant" || req.Header.Get("anthropic-version") != "2023-06-01" {
		t.Fatalf("anthropic headers missing: %v", req.Header)
	}
	if req.Header.Get("Authorization") != "Bearer sk-ant" {
		t.Fatalf("bearer fallback missing: %v", req.Header)
	}
	if req.Header.Get("Accept") != "text/event-stream" {
		t.Fatalf("accept=%q", req.Header.Get("Accept"))
	}
}

func TestAnthropicEndpointDo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path=%s", r.URL.Path)
		}
		if r.Header.Get("x-api-key") != "k" {
			t.Errorf("key=%q", r.Header.Get("x-api-key"))
		}
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	resp, err := (AnthropicEndpoint{BaseURL: srv.URL, APIKey: "k"}).Do(context.Background(), strings.NewReader(`{}`), "")
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusTeapot || !strings.Contains(string(b), "ok") {
		t.Fatalf("resp=%d body=%s err=%v", resp.StatusCode, b, err)
	}
}
