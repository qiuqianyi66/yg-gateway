// chatflow.go chatCompletions 阶段函数的落点。
//
// 背景：chatCompletions 曾是一个 847 行的单函数，同时承担准入、解析、会话派生、
// 出站改写、轮转重试、末端错误构造六件事。拆分按**原函数注释里已有的边界**进行
// （不是新设计的划分），每个阶段函数提取一段，主函数退化为编排。
//
// 拆分纪律：
//   - 每次只抽一个阶段，抽完立即跑 TestChatCompletionsBehaviorSnapshot（7 场景
//     行为快照），全绿才提交；
//   - 跨阶段共享状态用显式参数或结构体承载，**禁止**提升为包级变量（那是把局部
//     复杂度转成全局复杂度，属于假重构）；
//   - 纯计算与副作用分离：能做成纯函数的优先做成纯函数（可单独测试、无隐式耦合）。
package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"yg-gateway/internal/httpauth"
	"yg-gateway/internal/pool"
	"yg-gateway/internal/prompt"
	"yg-gateway/internal/session"
	"yg-gateway/internal/upstream"
)

// chatPrep 阶段①（准入之后：读取 + 单次解析 + 模型/Key 校验）的产物。
//
// 为什么用结构体而不是多返回值：阶段① 产出 11 个值，全部被后续阶段消费；
// 多返回值会让调用点变成一长串解构赋值，且新增字段时到处改签名。
//
// 纪律：这是**请求级**状态，只在本请求的生命周期内存在，绝不提升为包级变量。
type chatPrep struct {
	clientIP string
	body     []byte
	reqView  session.RequestView
	// viewOK 报告 body 是否被成功解析成 JSON 对象视图。下游的「是否带图」判定
	// 依赖它选路径：视图可用时走视图（与其余消费方共用同一份 messages 子树），
	// 不可用时回落字节路径（与旧行为一致）。
	viewOK        bool
	modelStr      string
	bareModel     string
	upstreamModel string
	realm         string
	modelRate     string
	authKey       *httpauth.Key
	peekStream    bool
	declaredTools map[string]bool
	st            *chatStat
	// interp 本请求的对话解读（interpret.go）。nil = 视图不可用或未解析。
	// 只读观察：供响应头 X-YG-* 与后续消费方使用，不改变发往上游的任何字节。
	interp *Interpretation
}

// prepareChatRequest 阶段①：客户端 IP 提取 → 读 body（含上限截断）→ 单次解析
// → 模型名/realm/别名解析 → 多 Key 约束校验 → 建请求级统计对象。
//
// 契约：**失败时已写好响应**（413/400），返回 ok=false，调用方直接 return。
//
// 刻意不搬走的两件事（留在主函数，因为它们的作用域必须是整个请求生命周期）：
//   - `defer h.cfg.Pool.ReleaseGlobal()`：搬进来会在本函数返回时提前释放全局
//     在途名额，让准入控制形同虚设（超限不再被拦）；
//   - `defer st.done()`：搬进来会让统计在阶段① 结束时就落日志，后面所有阶段
//     的耗时统计全部丢失。
//
// readAndParseBody 阶段①a：读 body（含上限）→ 形状守卫 → 单次视图解析 → 自动解读。
// 失败时已写好响应（413/400），返回 false。
//
// 入站请求体上限（F-001）：MaxBodyBytes > 0 时用 MaxBytesReader 截断，超大
// body 不会整体读进内存（否则 io.ReadAll 会把几 GB 的 body 一次性吞下——DoS）。
// 超限时 ReadAll 返回 *http.MaxBytesError，就地 413（语义精确，客户端可据此调整）。
// 缺省 0 = 不设上限（保留旧行为）。
//
// 视图只解析一次（F-701）：顶层惰性视图 + 子树按需解析；解析失败 → viewOK=false，
// 各消费方回落既有空值语义，与旧实现「各自解析失败」逐位一致。
func (h *Handler) readAndParseBody(w http.ResponseWriter, r *http.Request, p *chatPrep) bool {
	var body []byte
	var err error
	if h.cfg.MaxBodyBytes > 0 {
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, h.cfg.MaxBodyBytes))
	} else {
		body, err = io.ReadAll(r.Body)
	}
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeOpenAIError(w, http.StatusRequestEntityTooLarge, "request_too_large",
				fmt.Sprintf("request body exceeds %d bytes", mbe.Limit))
			return false
		}
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request", "read body: "+err.Error())
		return false
	}
	p.body = body

	// 入口形状守卫：非 JSON 对象（`null` / `[]` / 标量 / 空体）就地 400，
	// 不占账号名额、不打上游（见 body_shape.go 与 REQ-entry-body-shape-2026-11-19）。
	if rejectIfNotJSONObject(w, body) {
		return false
	}

	reqView, viewOK := session.ParseRequestView(body)
	if !viewOK {
		reqView = session.RequestView{}
	}
	p.reqView = reqView
	p.viewOK = viewOK

	// 对话解读（2026-12-03）：视图可用时就地算一次，纯规则、零模型调用。
	// 结果只通过响应头 X-YG-* 暴露给客户端，不改发往上游的任何字节。
	if viewOK {
		it := interpret(&reqView)
		p.interp = &it
		setInterpretHeaders(w, p.interp)
	}
	return true
}

func (h *Handler) prepareChatRequest(w http.ResponseWriter, r *http.Request) (*chatPrep, bool) {
	p := &chatPrep{}

	// 客户端 IP 提取（F-002：按受信任代理判定；未配置受信任代理时不采信伪造的
	// X-Forwarded-For，回落 TCP 对端）。透传与否由 upstream.PassthroughIP 决定，
	// 但这里先保证「采信」这件事是安全的。
	p.clientIP = extractClientIP(h.cfg.TrustedProxy, r)

	// 读 body（含上限）→ 形状守卫 → 单次视图解析 → 自动解读（抽成独立函数控体量）。
	if !h.readAndParseBody(w, r, p) {
		return nil, false
	}
	reqView := p.reqView

	// peek 只取 model 的原始字节与 stream 布尔：Model 声明为 json.RawMessage
	// 是为了判定原始 JSON 类型（missing/null/string/other 四态），不需要对整份
	// body 再解一遍。
	peekModel := reqView.Model()
	p.peekStream = reqView.Stream()
	modelKind := modelKindOf(peekModel) // "missing" / "null" / "string" / "other"
	// 字符串形态才解出裸值；missing/null/other 一律空串（与旧 peek.Model 同语义：
	// json.Unmarshal 到 string 时非字符串会被静默置零，result 同样是空串）。
	modelStr := ""
	if modelKind == "string" {
		// 忽略：modelKind 已确认是 JSON 字符串，残留错误只会让 modelStr 保持空串，
		// 不影响模型路由（路由按 modelKind 与原始字节判定）。
		_ = json.Unmarshal(peekModel, &modelStr)
	}
	p.modelStr = modelStr

	// 工具名名单：上游在没有 tools 的请求里会把工具调用吐成原生标记文本
	// （见 upstream/dsml.go），修复层用它做严格判定。名单来自「本请求声明的 tools」
	// 与「会话历史里出现过的工具名」两个来源——实测 tools 声明会在中转环节丢失，
	// 只认前者会让修复层在最需要它的场景下失效。
	// 在提示词/模型名改写之前取（那些改写不动 tools / messages[].tool_calls 子树）。
	// 走视图路径：与会话键/轮级键共用同一份 messages 子树，不重复解析。
	p.declaredTools = upstream.ToolNameAllowlistView(&reqView)

	// realm 前缀解析（D6）：model 名可能带 "[realm:]" 前缀。剥出 realm + bareModel，
	// bareModel 用于选号/粘性/出站 body 重写（前缀是网关侧路由协议，上游只认裸名）。
	// 裸名 → ("cn", 原串)，CN 现状零回归。
	realm, bareModel := resolveModel(modelStr)
	// auto 路由（autoroute.go）：显式请求 auto 时按请求形态选真实模型。
	// 必须在 applyModelAliases 之前——别名映射针对真实模型名。
	// 只改显式 auto，其余请求零变化（透明代理底线）。
	if bareModel == AutoModel {
		if picked, ok := h.resolveAutoModel(w, &reqView, realm, p); ok {
			bareModel = picked
		}
	}
	p.realm = realm
	p.bareModel = bareModel

	// 模型别名映射：bareModel 是客户端原始裸名（选号/白名单/用量/回包全用它）；
	// upstreamModel 是出站 body 真正发给上游的名。无映射时二者相等（零回归）。
	p.upstreamModel = applyModelAliases(bareModel, h.loadLive().ModelAliases)
	if h.cfg.Upstream != nil {
		p.modelRate = h.cfg.Upstream.ModelRate(realm, bareModel)
	}

	// 多 Key 约束校验（T6）：鉴权命中的 Key 的 realm / models 白名单，在选号/出站
	// 之前执行（ADR-001 §五）。不符合即 400，零上游消耗。
	// authKey 放进 chatPrep：下方用量记录要用它的 ID 做归因（ADR-001 F-005 二期），
	// 复用同一次匹配结果，不重新鉴权（身份一致性不变量）。
	p.authKey = authKeyFrom(r)
	if p.authKey != nil {
		if code, msg := h.checkKeyConstraints(p.authKey, modelStr, realm, bareModel, modelKind); code != "" {
			writeOpenAIError(w, http.StatusBadRequest, code, msg)
			return nil, false
		}
	}

	// 请求级统计：出口即打一行表格日志（任何路径都会走到）。
	// model 直接复用已解析的 modelStr（省掉一次全文档解析）；不可解析时
	// modelStr 为空 → 沿用 parseModelFromBody 的 "-" 兜底口径。
	p.st = newChatStat(time.Now(), modelStr, p.peekStream)
	if tr := requestTraceFrom(r); tr != nil {
		tr.stat = p.st
		// 来源在 ServeHTTP 入口采集（此时才知道开关与请求头），此处转交给统计对象，
		// 让 stdout 流水行与归档事件共用同一份来源值，两处不会漂移。
		p.st.clientIP, p.st.userAgent = tr.clientIP, tr.userAgent
	}
	return p, true
}

// upstreamMessageText 把上游错误 body 压成一句可读文本。
//
// 输入是 CodeBuddy 的 `{"code":11133,"msg":"...","requestId":"..."}` 或
// OpenAI 风格的 `{"error":{"message":"...","code":"..."}}`。不返回原始 JSON：
// error.message 是要给客户端直接展示的，嵌入 JSON 会让 OpenAI 客户端二次解析，
// 也会让 Anthropic SSE 的 error 事件变成转义后的嵌套 JSON。
// 解析失败（非 JSON / 空体）时退回原文，保证排障信息不丢。
func upstreamMessageText(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return raw
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return raw
	}
	// OpenAI 风格：{"error":{"message":"...","code":"..."}}。
	if e, ok := obj["error"].(map[string]any); ok {
		if m, ok := e["message"].(string); ok && strings.TrimSpace(m) != "" {
			m = strings.TrimSpace(m)
			if c, ok := e["code"].(string); ok && strings.TrimSpace(c) != "" {
				m = strings.TrimSpace(c) + ": " + m
			}
			// OpenAI 风格上游常把 requestId 放在 error 内层；不能丢，否则用户
			// 拿着错误文案也找上游客服对不上账。
			if rid, _ := e["requestId"].(string); strings.TrimSpace(rid) != "" {
				m += " (requestId " + strings.TrimSpace(rid) + ")"
			}
			return m
		}
	}
	// CodeBuddy 风格：{"code":11133,"msg":"...","requestId":"..."}。
	msg, _ := obj["msg"].(string)
	if strings.TrimSpace(msg) == "" {
		msg, _ = obj["message"].(string)
	}
	if strings.TrimSpace(msg) == "" {
		return raw
	}
	msg = strings.TrimSpace(msg)
	out := msg
	if v, ok := obj["code"]; ok {
		if c := strings.TrimSpace(fmt.Sprintf("%v", v)); c != "" {
			out = c + ": " + out
		}
	}
	if rid, _ := obj["requestId"].(string); strings.TrimSpace(rid) != "" {
		out += " (requestId " + strings.TrimSpace(rid) + ")"
	}
	return out
}

// finalErrorOf 把末端错误映射成 (status, code, msg, gateway_hint)。
//
// 这是 chatCompletions 阶段 ⑤「末端错误构造」的**纯计算部分**：不写响应、不改
// 统计，只做「错误 → 展示三元组」的映射。写回由调用方负责，因此本函数可以脱离
// HTTP 上下文单独测试。
//
// 语义（与原内联实现逐位一致）：
//   - 默认：503 + no_healthy_account（本地调度错误，无上游原文可透传，不编造）；
//   - 上游超时：区分文案 upstream_timeout（轮转已在传输层止损，排查方向与"没有
//     可用账号"完全不同）；
//   - 上游 *Error：按 Kind 映射状态码/业务码，且**上游原文优先**（透传
//     code/msg/requestId，不拼本地前缀）；
//   - 模型级阻塞：优先级最高，覆盖为 400 + model_unavailable（"你选的模型当前
//     不可用"不是"服务端过载"，客户端不该按可重试错误处理）；
//   - key 绑定账号组却选不到号：追加运维提示。
//
// 参数说明：hasImage 是 reqHasImage() 的**求值结果**（原闭包是惰性的，调用方在
// 需要时才求值；这里显式传入，避免本函数隐式持有请求态）。
func (h *Handler) finalErrorOf(
	lastErr error,
	modelBlock pool.ModelBlockStatus,
	groupFilteredOut bool,
	authKey *httpauth.Key,
	bareModel string,
	hasImage bool,
) (status int, code, msg, hint string) {
	status = http.StatusServiceUnavailable
	code = "no_healthy_account"
	msg = "all accounts are temporarily unavailable, please retry later"

	// 上游超时：轮转已在传输层分支止损（见 isUpstreamTimeout），这里给一条**能区分**
	// 的文案，别混进"没有可用账号"——两者的排查方向完全不同。
	if errors.Is(lastErr, errUpstreamTimeout) {
		code = "upstream_timeout"
		msg = "upstream timed out: rotation stopped (another account would hit the same slow upstream), please retry later"
	}

	// gateway_hint（末端透传）：上游错误按 Kind + 原文 + 请求形态判定；本地调度类
	// 错误（无上游原文）固定 no_healthy_account hint。
	hint = upstream.NoHealthyAccountHint()

	// upstreamMsgPassed 记录 msg 是否已被上游原文占据：模型级阻塞分支据此决定要不要
	// 覆盖 msg（上游原文优先，含 requestId）。
	upstreamMsgPassed := false
	var ue *upstream.Error
	if errors.As(lastErr, &ue) {
		hint = h.hintOf(ue.Kind, ue.Msg, bareModel, hasImage, ue)
		// 非 codebuddy provider 错误：状态码是端点给的，不是池内账号健康度；
		// 5xx 保留 503 可重试，4xx 用 502（不要把 provider 的 401 伪装成
		// “网关 key 失效”或“池里没号”）。原文仍由下方统一透传。
		if ue.Kind == upstream.ErrProvider {
			code = "upstream_error"
			status = http.StatusBadGateway
			if ue.Status >= 500 {
				status = http.StatusServiceUnavailable
			}
		}
		switch ue.Kind {
		case upstream.ErrSoftRate:
			status = http.StatusTooManyRequests
			code = "rate_limit_exceeded"
			msg = "rate limited: all accounts are cooling down, please wait a moment and try again"
		case upstream.ErrWafBlock:
			if h.wafIP.active() {
				// IP 级拦截措辞（fail-fast 终止路径）：网关出口 IP 被 WAF 拦截、
				// 轮转已止损、窗口过后自动解除。客户端提前重试无意义（换号不换 IP）；
				// 有上游原文时原文优先（下方统一）。
				code = "waf_ip_blocked"
				msg = "waf ip-level block: upstream firewall is blocking the gateway IP, rotation stopped; retry after the block window expires"
			}
		case upstream.ErrModelBlocked:
			// 11102「该后端无此模型」：上游原文（下方统一透传）已经写清了原因，但
			// code 此前停在默认的 no_healthy_account —— 那是"服务端过载"的语义，
			// 客户端据此会不断重试（#81 里就是 503 → 客户端自动重试 5 次），而真正
			// 该做的是换个模型。用 400 + 明确的 code 把不可重试的性质讲清楚。
			code = "model_unavailable"
			status = http.StatusBadRequest
			// 单次 11102 也通知（scope=single）：这可能是「该号没有这个模型」，
			// 是需要运维换号/换模型的信号，不只是用户选错模型。去抖在 Trigger 层
			// （同 Kind 5 分钟一次），不会造成风暴。
			if h.cfg.OnModelBlocked != nil {
				detail := fmt.Sprintf(`{"model":%q,"scope":"single","reason":%q}`, bareModel, ue.Msg)
				h.cfg.OnModelBlocked(bareModel, detail)
			}
		case upstream.ErrModelForbidden:
			// 11158 账号类型无模型权限：不是池故障，也不是请求畸形；400 +
			// 原文（含 requestId）让客户端明确「换号/换模型」的正确方向。
			code = "model_forbidden"
			status = http.StatusBadRequest
		}
		if s := strings.TrimSpace(ue.Msg); s != "" {
			// 上游原文优先：透传 code/msg/requestId，不拼接本地前缀；但必须压成
			// 一句可读文本——把上游 JSON 原样塞进 error.message 会让 OpenAI 客户端
			// 二次解析，也会让 Anthropic 流错误变成转义后的嵌套 JSON。
			msg = upstreamMessageText(s)
			upstreamMsgPassed = true
		}
		// 上游 5xx 不是“池里没有可用账号”：保留 503 的可重试语义，但把业务码
		// 改成 upstream_error，避免客户端/面板把上游过载读成本地调度失败。
		if ue.Kind == upstream.ErrServer {
			code = "upstream_error"
		}
	}

	// 模型级阻塞覆盖上面的通用文案（放在最后 = 优先级最高）。
	//
	// 为什么能覆盖 code 而不丢信息：modelBlock.Reason 就是 BlockModelBackoff 存下的
	// 上游原因，已在 hint 里原样带出，所以覆盖 message 不会丢掉上游信息，反而补上
	// 了上游不会告诉客户端的两件事——「有几个号被挡」和「最早什么时候解封」。
	//
	// 用 400 而非 503：这是"你选的这个模型当前不可用"，不是"服务端暂时过载"。
	// 换号重试必然同样失败，客户端不该按可重试错误处理。
	if modelBlock.Blocked {
		// 事件通知（super-agent Stage 1）：把「模型全池不可用」交给注入方，
		// 由它决定是否起一轮运维诊断。非阻塞契约由注入方保证；这里不做重试。
		// scope=pool 表示多号确认，比单次 11102 的 scope=single 更强。
		if h.cfg.OnModelBlocked != nil {
			detail := fmt.Sprintf(`{"model":%q,"scope":"pool","count":%d,"until":%q,"reason":%q}`,
				bareModel, modelBlock.Count, modelBlock.Until.Format(time.RFC3339), modelBlock.Reason)
			h.cfg.OnModelBlocked(bareModel, detail)
		}
		code = "model_unavailable"
		// 有上游原文时保留它（含 requestId，用户要拿去向上游反馈），只把"有几个号
		// 被挡、最早何时解封"这类本地调度信息放进 gateway_hint。
		if !upstreamMsgPassed {
			msg = "model is unavailable on every account (per-model cooldown), try another model"
		}
		hint = fmt.Sprintf("model_blocked: %d account(s) cooling down this model", modelBlock.Count)
		if !modelBlock.Until.IsZero() {
			hint += "; earliest unblock at " + modelBlock.Until.Format(time.RFC3339)
		}
		if s := strings.TrimSpace(modelBlock.Reason); s != "" {
			hint += "; upstream: " + s
		}
		// 同档位降级建议（modeltier.go）：11102 之后同组模型往往仍可用，直接告诉
		// 调用方换哪个，比只说 "try another model" 可执行。只建议、不改路由。
		if alts := SuggestModelFallback(bareModel); len(alts) > 0 {
			hint += "; try: " + strings.Join(alts, ", ")
		}
		status = http.StatusBadRequest
	}

	// P1-B：key 绑定了账号组但组里没选到号 → 在 hint 里给运维明确提示。
	// 只在「不是模型级阻塞」时加（modelBlock 已覆盖那一类，避免信息重复）。
	if groupFilteredOut && !modelBlock.Blocked && authKey != nil {
		hint += fmt.Sprintf("; note: API key is bound to account group %q, no healthy account in this group — check auth files group tag or the group name typo", authKey.Group)
	}

	return status, code, msg, hint
}

// deriveSessionKeys 阶段②「会话/轮级键派生」部分：会话级键、粘性绑定号、轮级键。
//
// 与粘性开关解耦：会话键的提取本身与是否启用粘性无关（关闭粘性时，会话头族的
// 聚合主键仍按会话级生成，不悄悄退化成轮级——issue #35 侧语义）。
//
// 参数 reqView 传指针而非值：RequestView 的子树解析结果缓存在视图内，值传递会让
// 每次调用各建一份缓存；本包多处消费同一份 messages 子树，共用才省。
func (h *Handler) deriveSessionKeys(reqView *session.RequestView, modelStr string) (sessKey, stickyUID, turnKey string) {
	// DisableSessionDerive 控制是否关闭「内容派生」回退（见 session.ExtractKeyOpt）。
	// 反向命名是为了零值安全——本包的单测大量用 Config{...} 部分字面量构造，
	// 正向命名（SessionDerive bool）会因零值 false 静默关掉派生、改变既有语义。
	sessKey = session.ExtractKeyOptView(reqView, !h.cfg.DisableSessionDerive)
	if h.cfg.Session != nil && sessKey != "" {
		// 按模型解析：绑定号在**当前模型**被 6004 限额时视为不可用 → 重新分配，
		// 而不是钉在限额号上反复失败（"限额后换不动号"的正解）。
		if uid, ok := h.cfg.Session.ResolveForModel(sessKey, modelStr); ok {
			stickyUID = uid
		}
	}

	// 轮级聚合键：按 body 里最后一条 user 消息派生（同轮内所有上游调用同键，
	// 换 user 消息换键）。#170 起带会话键的客户端也统一走轮级（对齐官方桌面 CLI
	// 的 X-Conversation-Request-ID 轮级语义——TraceStartHook 每次 USER_PROMPT_SUBMIT
	// 清空重生成），故不再限 sessKey=="" 才计算；sessKey 由调用方以复合键方式入键
	// （防不同会话同轮文本互撞）。
	// **必须在提示词改写之前取**——改写会动 messages 内容，之后取会让键漂移。
	turnKey = session.TurnKeyView(reqView)
	return sessKey, stickyUID, turnKey
}

// outboundPrep 阶段③（出站 body 准备）的产物。
type outboundPrep struct {
	body            []byte
	degradedApplied bool
	chatMeta        upstream.ChatMeta
}

// prepareOutbound 阶段③：系统提示词改写 → outbound model 名重写 → 会话头族构造。
//
// 三件事都在**轮转循环之外**做一次（每个请求一次）：循环内每次出站复用同一份
// body 与同一组会话头，换号/重试/降级都不发散。
//
// 参数 conversationReqHeader / traceID 取入站头的原值（由调用方从 *http.Request
// 取出后传入）——本函数不持有 *http.Request，依赖显式、可单独测试。
func (h *Handler) prepareOutbound(
	body []byte,
	reqView *session.RequestView,
	upstreamModel, modelStr, sessKey, turnKey string,
	conversationReqHeader, traceID string,
	agentKind string,
) outboundPrep {
	// 系统提示词改写（出站前、轮转前；每个请求一次）。
	//   - custom：用自有提示词替换客户端 system/developer（从源头消灭 system 指纹误报）。
	//   - append：开头连续 system/developer 块后插自有提示词，既有消息逐字不动
	//     （客户端项目规范/工具约定与网关提示词并用，issue #129）。
	//   - passthrough + 降级期：换 Degraded 中性提示词直达，不再先撞 400。
	//   - passthrough / append 非降级期：透传客户端原始 system（append 则再插一条网关 system）。
	// 降级裁决：append 在降级期退化为 replace（Rewrite(Degraded)）——append 带
	// 指纹原文重试是确定性再撞墙，replace 是一次性最小抢救（issue #129 设计 §4）。
	// append 对 coding agent 跳过：deepseek-harness 一类自带完整 system（项目规范、
	// 工具约定、语言策略），网关 persona 是给通用 chat 助手写的，追加会与它的既有
	// 指令冲突，还白占 ~400 token。append 模式本就不删原 system，跳过不增加指纹
	// 误报面（2026-12-02 真机流量复核，DSH 937 条无一条命中 11128）。
	degradedApplied := false
	if h.cfg.PromptMode == "custom" && h.cfg.PromptText != "" {
		body = prompt.Rewrite(body, h.cfg.PromptText)
	} else if h.cfg.PromptMode == "append" && h.cfg.PromptText != "" && !h.degrade.Active() &&
		agentKind != AgentKindDeepSeekHarness {
		body = prompt.Append(body, h.cfg.PromptText)
	} else if (h.cfg.PromptMode == "passthrough" || h.cfg.PromptMode == "append") && h.degrade.Active() {
		body = prompt.Rewrite(body, prompt.Degraded)
		degradedApplied = true
	}

	// outbound model 名重写：realm 前缀是网关侧路由协议，上游不认前缀；
	// 若配置了 model_aliases，客户端短名也要替换成上游实际名。
	// 回包给客户端的 delta.Model 仍用客户端原始名 bareModel（不暴露映射）。
	if upstreamModel != modelStr {
		body = rewriteModel(body, upstreamModel)
	}

	// 会话头族（issue #35）：后台按 X-Conversation-Request-ID（对话轮级）聚合请求，
	// 官方客户端一次 user send 内所有 tool call/重试/换号复用同一个 ID。此处**轮转
	// 循环外**生成一次，循环内每次出站原样复用 → 换号/重试/降级全部同 ID，后台不再
	// 碎片化（此前网关一个都不发，上游按 HTTP 请求逐条记账，同一对话几十上百个
	// RequestID）。
	//   - conversationID：body 提取（透传客户端原值，缺省空串——不伪造）；
	//   - conversationRequestID：入站 X-Conversation-Request-ID 透传优先，否则按
	//     粘性 key 进程内稳定生成；粘性 key 也空时走轮级兜底（TurnKey/TurnRequestID），
	//     无 user 消息时退化成本请求级随机——轮转内捕获一次即共享；
	//   - messageID 在 ChatHeaders 内每条消息生成（消息级独立，无需外部可见）。
	// 缓存键会话段：显式会话标识优先；无会话标识时回退**内容派生键**（不受
	// DisableSessionDerive 影响——路由打散归路由，缓存复用归缓存）。否则
	// deepseek-harness 等无会话标识客户端同账号所有请求共用定值键，多个
	// 子会话互相覆盖缓存 → 间歇性整段 miss（2026-10-15 计划 Task 3 识别未落地）。
	convID := session.ResolveConversationIDView(reqView)
	if convID == "" {
		convID = session.CacheConversationFallback(reqView)
	}
	chatMeta := upstream.ChatMeta{ConversationID: convID}
	switch {
	case conversationReqHeader != "":
		chatMeta.ConversationRequestID = conversationReqHeader
	case turnKey != "" && sessKey != "":
		// 轮级复合键：sessKey 入键防跨会话同轮文本互撞（#170 统一轮级）。
		chatMeta.ConversationRequestID = session.TurnRequestID(sessKey + ":" + turnKey)
	case turnKey != "":
		// 无会话键客户端：纯轮级键（既有兜底语义不变，存量会话键值零漂移）。
		chatMeta.ConversationRequestID = session.TurnRequestID(turnKey)
	case sessKey != "":
		// 残留空态兜底（无 user 消息/无可签名内容）：会话级聚合，好于请求级随机。
		chatMeta.ConversationRequestID = session.RequestIDForKey(sessKey)
	default:
		// 无会话键也无轮级键：请求级随机（轮转内捕获一次即共享）。
		chatMeta.ConversationRequestID = session.TurnRequestID("")
	}
	chatMeta.TraceID = traceID

	return outboundPrep{body: body, degradedApplied: degradedApplied, chatMeta: chatMeta}
}
