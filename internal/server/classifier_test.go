// classifier_test.go 分类器的契约：解析、缓存、失败静默。
package server

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func resetClassifier(t *testing.T) {
	t.Helper()
	classifyCache.Lock()
	classifyCache.m = map[string]classifyEntry{}
	classifyCache.Unlock()
	classifyQuiet.Lock()
	classifyQuiet.until = time.Time{}
	classifyQuiet.Unlock()
}

func TestParseClassification(t *testing.T) {
	cases := []struct {
		in     string
		intent string
		diff   int
		ok     bool
	}{
		{"2 3", "code_debug", 3, true},
		{"7 1", "chat", 1, true},
		{" 1 4 \n", "code_write", 4, true},
		{"0 2", "", 0, false},
		{"9 2", "", 0, false},
		{"2", "", 0, false},
		{"abc def", "", 0, false},
	}
	for _, c := range cases {
		got, err := parseClassification(c.in)
		if c.ok != (err == nil) {
			t.Fatalf("%q: err=%v", c.in, err)
		}
		if c.ok && (got.Intent != c.intent || got.Difficulty != c.diff) {
			t.Fatalf("%q: got=%+v", c.in, got)
		}
	}
}

func TestClassifyCachesRepeatedMessage(t *testing.T) {
	resetClassifier(t)
	var calls int32
	cfg := &SelfCallConfig{Classify: func(ctx context.Context, system, user string) (string, error) {
		atomic.AddInt32(&calls, 1)
		return "2 3", nil
	}}
	h := NewHandler(Config{SelfCall: cfg})
	c1 := h.classify("fix this bug")
	if c1.Intent != "code_debug" || c1.Difficulty != 3 || c1.Source != "classify" {
		t.Fatalf("首次分类：%+v", c1)
	}
	c2 := h.classify("fix this bug")
	if c2.Source != "cache" {
		t.Fatalf("第二次应命中缓存：%+v", c2)
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("上游应只被调 1 次，实际 %d", n)
	}
}

func TestClassifyFailsClosedAndSilences(t *testing.T) {
	resetClassifier(t)
	var calls int32
	cfg := &SelfCallConfig{Classify: func(ctx context.Context, system, user string) (string, error) {
		atomic.AddInt32(&calls, 1)
		return "", errors.New("upstream 500")
	}}
	h := NewHandler(Config{SelfCall: cfg})
	if c := h.classify("hello"); c.Source != "fallback" {
		t.Fatalf("失败应降级：%+v", c)
	}
	// 静默期内不再发请求。
	if c := h.classify("another"); c.Source != "fallback" {
		t.Fatalf("静默期应降级：%+v", c)
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("静默期不应再调上游，实际 %d 次", n)
	}
}

func TestClassifyOffWithoutSelfCall(t *testing.T) {
	resetClassifier(t)
	h := NewHandler(Config{})
	if c := h.classify("hi"); c.Source != "off" {
		t.Fatalf("未配置应返回 off：%+v", c)
	}
}

func TestLastUserMessage(t *testing.T) {
	body := `{"messages":[{"role":"user","content":"first"},{"role":"assistant","content":"ok"},{"role":"user","content":"second"}]}`
	v := mustView(t, body)
	if got := lastUserMessage(v); got != "second" {
		t.Fatalf("got %q", got)
	}
	// 数组形态返回空串。
	arr := `{"messages":[{"role":"user","content":[{"type":"text","text":"x"}]}]}`
	if got := lastUserMessage(mustView(t, arr)); got != "" {
		t.Fatalf("数组形态应返回空，got %q", got)
	}
}
