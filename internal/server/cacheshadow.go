// cacheshadow.go 缓存影子统计（F4）：只量化「如果做精确响应缓存，能命中多少」，
// **不改响应、不省上游调用**。
//
// 为什么先影子：精确缓存（F5）会改变账号计数、usage 归因与 TTL 语义，风险不小。
// 先用零行为代价的统计回答一个数：同一模型 + 同一请求体在 10 分钟窗口内重复出现
// 的比例。≥15% 才值得做 F5；低于门槛就停在这里，不引入缓存一致性负担。
//
// 口径与局限（必须一起读）：
//   - 指纹 = 裸模型名 + 请求体原文的 SHA-256。请求体含 stream 标记与温度等，
//     因此「流式/非流式」不会互相算命中（保守，不虚高）。
//   - 只回答「重复了多少次」，不保证第一次请求成功——失败重试也会被计入。
//     这是**潜在**命中率，不是真实可省成本；F5 落地时要用成功响应才写缓存。
//   - 进程内、重启清零；容量 2048 条，超出先清过期再淘汰任意一条（防御无界内存）。
package server

import (
	"crypto/sha256"
	"sync"
	"sync/atomic"
	"time"
)

const (
	cacheShadowTTL = 10 * time.Minute
	cacheShadowCap = 2048
)

type cacheShadow struct {
	mu      sync.Mutex
	entries map[[32]byte]time.Time
	total   atomic.Int64
	hit     atomic.Int64
}

func newCacheShadow() *cacheShadow {
	return &cacheShadow{entries: map[[32]byte]time.Time{}}
}

// note 记一次请求；同指纹在 TTL 内出现过则 potential hit +1。
func (c *cacheShadow) note(model string, body []byte, now time.Time) {
	if c == nil {
		return
	}
	c.total.Add(1)
	// 一次拼接后做 SHA-256：避免三处 Write 的 error 忽略点（Hash.Write 实际永不失败，
	// 但 R10 要求每个忽略点都有论证——直接不用忽略更干净）。
	buf := make([]byte, 0, len(model)+1+len(body))
	buf = append(buf, model...)
	buf = append(buf, 0)
	buf = append(buf, body...)
	key := sha256.Sum256(buf)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[[32]byte]time.Time{}
	}
	if t, ok := c.entries[key]; ok && now.Sub(t) <= cacheShadowTTL {
		c.hit.Add(1)
	}
	c.entries[key] = now
	if len(c.entries) > cacheShadowCap {
		for k, t := range c.entries {
			if now.Sub(t) > cacheShadowTTL {
				delete(c.entries, k)
			}
		}
		for k := range c.entries {
			if len(c.entries) <= cacheShadowCap {
				break
			}
			delete(c.entries, k)
		}
	}
}

// snapshot 返回 (total, potential hits)。
func (c *cacheShadow) snapshot() (int64, int64) {
	if c == nil {
		return 0, 0
	}
	return c.total.Load(), c.hit.Load()
}
