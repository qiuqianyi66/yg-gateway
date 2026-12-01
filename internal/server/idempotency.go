// idempotency.go Idempotency-Key 支持（P1-3，2026-11-30）。
//
// 为什么需要：agent 客户端（Codex / Cline / LangGraph 节点）在网络超时后会自动重发
// 同一条 chat 请求。网关此前没有幂等语义，重发就是**再做一次上游调用、再扣一次积分**
// ——一次抖动两次成本，长任务里这类重发是常态。
//
// 口径（刻意收窄，不做「事务性保证」）：
//   - 只对**非流式** /v1/chat/completions 生效；带 stream:true 一律忽略（流的回放
//     语义是另一件事，半截流的重放比重做更糟）；
//   - 请求头 Idempotency-Key + 下游 Key 身份共同构成作用域：不同 key 用同一字符串
//     互不影响（否则 A 的 key 能读到 B 的响应体）；
//   - 60s 内的同 key 同 body → 直接回放上次响应（加 X-Idempotent-Replay: 1）；
//   - 同 key 不同 body → 400 idempotency_conflict（这是客户端 bug，不是重试）；
//   - 同 key 同 body 但首个请求还在飞 → 409 idempotency_in_progress（让客户端退避，
//     不做请求合并——合并要在 handler 里等另一个 goroutine 的写结果，复杂度不值）；
//   - 只缓存 2xx 且 body ≤256KB 的响应；总量 ≤16MB，内存 LRU，不落盘（重启即清，
//     幂等窗口只需覆盖一次网络抖动）；
//   - 失败响应不缓存：让重试真的能重试。
package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sync"
	"time"
)

const (
	idemTTL       = 60 * time.Second
	idemMaxBody   = 256 << 10
	idemMaxTotal  = 16 << 20
	idemHdrKey    = "Idempotency-Key"
	idemHdrReplay = "X-Idempotent-Replay"
)

type idemEntry struct {
	hash   string
	at     time.Time
	done   bool
	status int
	body   []byte
	ctype  string
}

func (e *idemEntry) size() int {
	return len(e.body) + 64
}

// idemStore 进程内幂等窗口（见文件头口径）。
type idemStore struct {
	mu    sync.Mutex
	m     map[string]*idemEntry
	bytes int
}

func newIdemStore() *idemStore { return &idemStore{m: map[string]*idemEntry{}} }

// sweepLocked 清过期条目（调用方持锁）。每 request 调一次，条目数在窗口内很小。
func (s *idemStore) sweepLocked(now time.Time) {
	for k, e := range s.m {
		if now.Sub(e.at) > idemTTL {
			s.bytes -= e.size()
			delete(s.m, k)
		}
	}
}

// begin 登记一个请求。结果四态：
//   - replay != nil：直接回放该响应；
//   - conflict：同 key 不同 body；
//   - inflight：同 key 同 body 但首个请求未完成；
//   - 否则登记成功，调用方结束后必须 finish/abort。
func (s *idemStore) begin(scope, key, hash string) (replay *idemEntry, conflict, inflight bool) {
	now := time.Now()
	full := scope + "\x00" + key
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
	if e, ok := s.m[full]; ok {
		if e.hash != hash {
			return nil, true, false
		}
		if !e.done {
			return nil, false, true
		}
		// 回放副本：调用方在锁外写响应，不能让它读到后续被 evict 的切片。
		cp := *e
		cp.body = append([]byte(nil), e.body...)
		return &cp, false, false
	}
	e := &idemEntry{hash: hash, at: now, done: false}
	s.m[full] = e
	s.bytes += e.size()
	// 总量上限：从最早的 done 条目开始 evict（pending 不能删，否则并发重试会双打）。
	for s.bytes > idemMaxTotal {
		var oldestKey string
		var oldest *idemEntry
		for k, v := range s.m {
			if !v.done {
				continue
			}
			if oldest == nil || v.at.Before(oldest.at) {
				oldestKey, oldest = k, v
			}
		}
		if oldest == nil {
			break
		}
		s.bytes -= oldest.size()
		delete(s.m, oldestKey)
	}
	return nil, false, false
}

// finish 结束登记：2xx 且不超限才落缓存，否则删除（重试可重做）。
func (s *idemStore) finish(scope, key string, status int, body []byte, ctype string) {
	full := scope + "\x00" + key
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.m[full]
	if !ok {
		return
	}
	if status < 200 || status >= 300 || len(body) > idemMaxBody {
		s.bytes -= e.size()
		delete(s.m, full)
		return
	}
	e.status, e.body, e.ctype, e.done = status, body, ctype, true
	s.bytes += len(body)
}

// abort 放弃登记（上游失败 / 客户端断流）：删掉 pending，让重试可以重做。
func (s *idemStore) abort(scope, key string) {
	full := scope + "\x00" + key
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.m[full]; ok && !e.done {
		s.bytes -= e.size()
		delete(s.m, full)
	}
}

// idemScope 幂等作用域 = 下游 Key 身份（未启用鉴权时 "anon"）。
func idemScope(r *http.Request) string {
	if k := authKeyFrom(r); k != nil && k.ID != "" {
		return "key:" + k.ID
	}
	return "anon"
}

func idemHash(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// captureWriter 旁路抓响应（只抓 body/status，不改写字节）；超限后停止抓取。
type captureWriter struct {
	http.ResponseWriter
	status   int
	buf      bytes.Buffer
	overflow bool
}

func (c *captureWriter) WriteHeader(code int) {
	if c.status == 0 {
		c.status = code
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *captureWriter) Write(p []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	if !c.overflow {
		if c.buf.Len()+len(p) > idemMaxBody {
			c.overflow = true
			c.buf.Reset()
		} else {
			c.buf.Write(p)
		}
	}
	return c.ResponseWriter.Write(p)
}

// Flush 透传（非流式路径理论上不用，但 ResponseWriter 接口要完整）。
func (c *captureWriter) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
