// Package provider 定义上游提供方的**静态枚举**：走什么协议族（Kind）、额度怎么算
// （QuotaKind）。装配与注册表由 cmd/server 的 provider_wiring 直接按 config.providers[]
// 建 map 完成——本包不持有任何状态、不做注册表（2026-11-14 精简：Registry 层从未被
// 生产接线，留着是「看起来能用、实际空转」的误导，已删；二期若需要注册表按 ADR-026 重建）。
//
// 定位（ADR-026）：本包只回答「这个上游是什么形状」。**禁止**加入运行期状态
// （剩余额度 / 健康分 / 冷却 / 在途数）——那些仍归 internal/pool。这条边界是
// 并存期（provider 抽象 + 现有 credits 状态机）防止两处概念漂移的唯一约束。
//
// 依赖纪律：叶子层，零 internal 依赖。新增 internal import 前必须更新
// scripts/check-boundaries.ps1 的 allow 表并说明理由。
package provider

// Kind 上游协议族——区分的是**报文形态**，不是厂商。
// 两个不同厂商若都是 OpenAI 兼容，用 KindOpenAICompat 即可，各自靠 config 的 id 区分。
type Kind string

const (
	// KindCodeBuddy 腾讯 WorkBuddy / CodeBuddy 逆向 OAuth 协议。
	// R8 冻结：三段式 UA、wb2api-<ms> conversationId、chatcmpl-wb2api 哨兵
	// 属于该协议族的报文内容，不得因为 provider 化而改名或参数化。
	KindCodeBuddy Kind = "codebuddy"
	// KindOpenAICompat 任意 OpenAI 兼容端点（/chat/completions + Bearer）。
	KindOpenAICompat Kind = "openai_compat"
	// KindArk 火山方舟 Ark（OpenAI 兼容族，但模型目录与额度口径独立登记）。
	KindArk Kind = "ark"
	// KindAnthropic Anthropic Messages 协议族（/v1/messages + x-api-key）。
	// F7：出站 adapter 在 server 层把 OpenAI chat 翻译成 Anthropic Messages，
	// 再把响应/事件流转回 OpenAI——两端协议都由网关终结。
	KindAnthropic Kind = "anthropic"
)

// QuotaKind 额度语义——决定「剩余额度」是什么意思，选号策略据此分派。
// 不要把配额语义压进同一种数值：积分是「会到期烧掉的批次」，余额是「充值后
// 递减的钱」，滚动窗口是「5 小时/每周重置的额度」。
type QuotaKind string

const (
	// QuotaCredits 积分批次：有到期时间、可保底、可按模型实测成本分层（CodeBuddy）。
	QuotaCredits QuotaKind = "credits"
	// QuotaMetered 按量计费：余额 / 免费额度，无到期批次（Ark / OpenAI）。
	QuotaMetered QuotaKind = "metered"
	// QuotaWindow 滚动窗口：5 小时 / 每周重置（订阅型账号）。
	QuotaWindow QuotaKind = "window"
)

// Preset 常见 OpenAI 兼容厂商的静态接入参数。
//
// 只收敛「容易写错且相对稳定」的 base_url / kind / quota / 默认模型；凭证永不进
// preset（必须由配置或 auths 提供）。preset 只是配置糖：显式字段优先，厂商改版时
// 仍可在 config 覆盖。新增 preset 必须在 README 写明实测日期与限制，禁止把未验证
// 的模型当成可用承诺。
type Preset struct {
	ID      string
	Kind    Kind
	Quota   QuotaKind
	BaseURL string
	Models  []string
	// Notes 面向运维的限制说明（免费额度/速率/上下文），不参与出站。
	Notes string
	// Free 免费额度形态（F1）。nil = 未知/不适用——**不要**用零值 FreeSpec 顶替。
	Free *FreeSpec
}

// ---------------------------------------------------------------------------
// FreeSpec：把「免费额度长什么样」变成数据（F1）
// ---------------------------------------------------------------------------

// FreeForm 免费额度形态，与 REQ-station-v2 §三 的 A/B/C/D 一一对应。
//
// 为什么用形态而不是厂商：接第 4 家时真正决定代码形状的是「额度怎么来、怎么没」，
// 不是「谁家的」。
type FreeForm string

const (
	// FreePermanent A：永久免费模型（定价为 0，无到期）。
	FreePermanent FreeForm = "A"
	// FreeGrant B：新客/周期发放的额度（会到期或按周期重置）。
	FreeGrant FreeForm = "B"
	// FreeClient C：只在官方客户端内可用的积分（需客户端指纹，403 风险最高）。
	FreeClient FreeForm = "C"
	// FreeData D：授权数据采集换取的算力（次日返包）。
	FreeData FreeForm = "D"
)

// ResetKind 额度重置方式。空串 = **未知**，不是 "none"（四态纪律：
// 「不知道」与「不重置」是两个不同的事实，压成一个值会让选号把未知当永久）。
type ResetKind string

const (
	ResetUnknown   ResetKind = ""
	ResetNone      ResetKind = "none"  // 不重置（一次性/永久）
	ResetDaily     ResetKind = "daily" // 每日固定时刻重置，不结转
	ResetRolling5h ResetKind = "rolling_5h"
	ResetWeekly    ResetKind = "weekly"
	ResetMonthly   ResetKind = "monthly"
	ResetOneShot   ResetKind = "one_shot" // 一次性发放，用完即止（有 expires_at）
)

// FreeLimits 速率/日限。三列都是指针：nil = 未知（序列化时省略），
// 禁止写 0 ——0 会被调度器读成「不能用」。
type FreeLimits struct {
	RPM           *int `json:"rpm,omitempty"`
	TPM           *int `json:"tpm,omitempty"`
	DailyRequests *int `json:"daily_requests,omitempty"`
	// DailyTokens 每日 token 上限（tpd）。nil = 未知；运行期暂不硬判（需要逐请求
	// token 累计，属 usage 归因的下一刀），先作为数据与展示口径。
	DailyTokens *int `json:"daily_tokens,omitempty"`
}

// FreeSpec 一家上游的免费额度形态（纯数据，不参与出站、不参与选号）。
//
// 落在这里而不是 provider 运行期状态里，是因为它回答的是「这家额度是什么形状」，
// 与 ADR-026 的边界一致：运行期余额/健康仍归 pool。
type FreeSpec struct {
	Form       FreeForm   `json:"form"`
	ResetKind  ResetKind  `json:"reset_kind,omitempty"`
	ResetAt    string     `json:"reset_at,omitempty"` // 如 "00:00"；未知省略
	Limits     FreeLimits `json:"limits"`
	ExpiresAt  string     `json:"expires_at,omitempty"` // 一次性额度的到期日；无/未知省略
	VerifiedAt string     `json:"verified_at,omitempty"`
	Notes      string     `json:"notes,omitempty"`
	// RequiresCard 免费额度是否需要绑定银行卡（freellm 同字段口径）。
	// 只做展示/准入提示，不参与出站：卡是账号供给问题，网关不代绑。
	RequiresCard bool `json:"requires_card,omitempty"`
}

func intPtr(v int) *int { return &v }

// Presets 已登记的厂商预设（当前只登记有公开 OpenAI 兼容文档的 Cerebras）。
//
// Cerebras 免费层不是“无限免费”：官方 rate-limit 文档给出 Free Trial $5 额度与
// 分模型 RPM/TPM 上限（gpt-oss-120b 5 RPM / 30K TPM，qwen-3.8-27b 300 RPM /
// 150K TPM）；额度/模型会变，config 仍应显式覆盖 models。
var Presets = map[string]Preset{
	"cerebras": {
		ID:      "cerebras",
		Kind:    KindOpenAICompat,
		Quota:   QuotaMetered,
		BaseURL: "https://api.cerebras.ai/v1",
		Models:  []string{"gpt-oss-120b", "qwen-3.8-27b"},
		Notes:   "Free Trial $5 / rate-limited; verify model IDs before enabling",
	},
	// 七牛 Conatus Free（F2 的 representative：reset=daily）。
	// 额度原文口径：实名后每日 1 亿；单笔已到账 >100 元充值后每日 10 亿；每日 00:00
	// 重置不结转；用尽**直接拒**（不扣余额、不自动切模型）→ 403/400 带额度语义。
	// 截止日有两套口径（11-30 / 12-31），故 verified_at 必填、到期前 7 天预警。
	"qiniu": {
		ID:      "qiniu",
		Kind:    KindOpenAICompat,
		Quota:   QuotaMetered,
		BaseURL: "https://api.qnaigc.com/v1",
		// Models 来自 2026-11-30 公开 /v1/models 实拉的 4 条 `-free`（92 个模型里筛出）；
		// 免费模型会增减，别把这份名单当长期契约——用前重拉一次。
		Models: []string{
			"qiniu/conatus-free",
			"z-ai/glm-4.5-air-free",
			"moonshotai/kimi-k3-free",
			"nvidia/nemotron-3-ultra-550b-a55b0-free",
		},
		Notes: "实名后日 1 亿 token（>100 元到账后日 10 亿）；00:00 重置不结转；用尽直接拒",
		Free: &FreeSpec{
			Form:       FreeGrant,
			ResetKind:  ResetDaily,
			ResetAt:    "00:00",
			Limits:     FreeLimits{}, // 日请求/RPM 官方未给 → 未知，省略
			VerifiedAt: "2026-11-29",
			Notes:      "截止日两套口径（11-30 / 12-31），需每天复核",
		},
	},
	// 讯飞星辰（F3 的 representative：reset=one_shot，31 天）。
	// 注意：额度自注册起算 —— 早注册会白耗，接入要挑时机。
	"xfyun": {
		ID:      "xfyun",
		Kind:    KindOpenAICompat,
		Quota:   QuotaMetered,
		BaseURL: "https://maas-api.cn-huabei-1.xf-yun.com/v2",
		Models:  []string{"spark-x2.6"},
		Notes:   "新客 10 亿 / 31 天（自注册起算）；另有 /anthropic 端点（出站 adapter 未做）",
		Free: &FreeSpec{
			Form:       FreeGrant,
			ResetKind:  ResetOneShot,
			Limits:     FreeLimits{},
			VerifiedAt: "2026-11-29",
			Notes:      "expires_at 由注册日 +31 天推出，注册后必须回填",
		},
	},
	// 智谱 BigModel（F4 的 representative：reset=none，永久免费）。
	"zhipu": {
		ID:      "zhipu",
		Kind:    KindOpenAICompat,
		Quota:   QuotaMetered,
		BaseURL: "https://open.bigmodel.cn/api/paas/v4",
		Models:  []string{"glm-4.7-flash", "glm-4.6v-flash"},
		Notes:   "GLM-4.7-Flash 全免费（200K）；另有 /api/anthropic 与 Responses 端点",
		Free: &FreeSpec{
			Form:       FreePermanent,
			ResetKind:  ResetNone,
			Limits:     FreeLimits{}, // 官方价目页只写「免费」，未给 RPM/TPM → 未知（社区实测约 1 req/s，不写进契约）
			VerifiedAt: "2026-11-30",
			Notes:      "GLM-4.7-Flash / GLM-4.6V-Flash 永久免费；需实名；新用户另有 2000 万 tokens 赠额",
		},
	},
	// 腾讯 TokenHub（旧混元平台 2026-09-30 已下线，官方迁移目标就是这里）。
	// OpenAI 兼容 base_url 见下线公告；免费包按模型发放、需在控制台开「免费体验」。
	"tokenhub": {
		ID:      "tokenhub",
		Kind:    KindOpenAICompat,
		Quota:   QuotaMetered,
		BaseURL: "https://tokenhub.tencentmaas.com/v1",
		Models:  []string{"hy3-preview"},
		Notes:   "新用户免费包按模型发（50 万 / 100 万 tokens，90 天，活动截至 2026-12-31）；模型 id 以控制台为准",
		Free: &FreeSpec{
			Form:       FreeGrant,
			ResetKind:  ResetOneShot,
			Limits:     FreeLimits{},
			VerifiedAt: "2026-11-30",
			Notes:      "每个主账号限领一次；HY 2.0 / GLM-5 / Deepseek / kimi 等各自独立额度",
		},
	},
	// 阿里云百炼（OpenAI 兼容模式）。每模型独立 100 万 tokens，90 天，需实名，
	// 仅华北2（北京）地域享免费额度；用完即停开关默认关，务必先开（防自动转按量扣费）。
	"bailian": {
		ID:      "bailian",
		Kind:    KindOpenAICompat,
		Quota:   QuotaMetered,
		BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1",
		Models:  []string{"qwen3.7-flash", "qwen3.8-flash"},
		Notes:   "每模型 100 万 tokens / 90 天；需实名；仅北京地域；先开「免费额度用完即停」",
		Free: &FreeSpec{
			Form:       FreeGrant,
			ResetKind:  ResetOneShot,
			Limits:     FreeLimits{},
			VerifiedAt: "2026-11-30",
			Notes:      "额度按模型独立计算、不互通；快照版与别名各算一份",
		},
	},
	// 火山方舟 Ark（OpenAI 兼容 /chat/completions）。
	//
	// base_url 有两条，**用错会多花钱**（官方 Coding Plan 文档原文：请勿使用
	// /api/v3，接入会产生额外费用）：
	//   - 按量计费：https://ark.cn-beijing.volces.com/api/v3
	//   - Coding Plan 订阅：https://ark.cn-beijing.volces.com/api/coding/v3
	// preset 默认按量入口；订阅用户必须显式覆盖 base_url。
	//
	// 模型 ID 带日期后缀（如 -260915），方舟会定期下线旧版本（1-6-250615 已标
	// 即将下线）；用前重拉 /v1/models 核对，别把这份名单当长期契约。
	"ark": {
		ID:      "ark",
		Kind:    KindArk,
		Quota:   QuotaMetered,
		BaseURL: "https://ark.cn-beijing.volces.com/api/v3",
		Models: []string{
			"doubao-seed-evolving",
			"doubao-seed-2-1-pro-260915",
			"doubao-seed-2-0-lite-260428",
			"doubao-seed-2-0-mini-260428",
		},
		Notes: "按量入口 /api/v3；Coding Plan 订阅必须改 base_url 为 /api/coding/v3（官方明确 /api/v3 会额外扣费）；模型 ID 以控制台为准，旧版本会下线",
	},
}

// LookupPreset 返回预设副本（Models 切片与 Free 指针都复制，调用方可安全覆盖——
// 共享 *FreeSpec 会让调用方的改动悄悄影响下一次查表）。
func LookupPreset(id string) (Preset, bool) {
	p, ok := Presets[id]
	if !ok {
		return Preset{}, false
	}
	p.Models = append([]string(nil), p.Models...)
	if p.Free != nil {
		f := *p.Free
		p.Free = &f
	}
	return p, true
}
