# check-boundaries.ps1 — 模块依赖方向守卫
#
# 为什么需要：本仓库当前的依赖方向是**正确的**（server→pool 单向，无环），
# 但没有任何机器校验。一次随手 import 就能引入循环依赖，而这种错误在 Go 里
# 是编译期硬失败，往往等到重构很大一片时才暴露。
#
# 设计取舍：白名单式（只允许列出的方向），而不是黑名单式（只禁几条）。
# 理由：新包被随手引入时，白名单会**默认拒绝**，迫使人显式声明它属于哪一层；
# 黑名单则会默认放行，直到有人记得来更新。
#
# 用法：
#   pwsh -File scripts/check-boundaries.ps1        # 检查
#   pwsh -File scripts/check-boundaries.ps1 -Fix   # 打印当前实际依赖（用于更新白名单）
#
# 退出码：0 = 通过；1 = 存在违规依赖；2 = 脚本自身执行失败

param(
    [switch]$Fix
)

$ErrorActionPreference = 'Stop'

# 定位仓库根（脚本在 scripts/ 下，向上一级）
$repoRoot = Split-Path -Parent $PSScriptRoot
Set-Location $repoRoot

# go 工具链解析：候选逐个**实跑 version 验证**（不能只 Test-Path——go.exe 可能损坏），
# YG_GO_EXE 提供用户级覆盖；全部失败退出码 2（= 脚本自身执行失败）。
function Resolve-GoExe {
    $cands = @()
    if ($env:YG_GO_EXE) { $cands += $env:YG_GO_EXE }
    $cands += @('C:\Program Files\Go\bin\go.exe', 'go')
    foreach ($c in $cands) {
        if (-not $c) { continue }
        $v = @()
        try { $v = @(& $c version 2>$null) } catch { continue }
        if ($LASTEXITCODE -eq 0 -and (($v -join ' ') -match '^go version')) { return $c }
    }
    return $null
}
$goExe = Resolve-GoExe
if (-not $goExe) {
    Write-Host '错误：没有可用的 go 工具链（YG_GO_EXE / C:\Program Files\Go\bin\go.exe / PATH go 均实跑验证失败）' -ForegroundColor Red
    Write-Host '  修复：setx YG_GO_EXE <可用工具链的 go.exe 路径>（无需管理员），或重装 Go（≥ go.mod 要求版本）。' -ForegroundColor Red
    exit 2
}

$module = 'yg-gateway'

# ---------------------------------------------------------------------------
# 允许矩阵：key = 源包（internal/ 下的一级目录 或 cmd/server）
#           value = 该包允许 import 的 internal 目标包列表
# 说明："*" 表示允许依赖所有 internal 包（顶层装配层才该有此权限）
# ---------------------------------------------------------------------------
#
# ⚠️ 本表由 `pwsh -File scripts/check-boundaries.ps1 -Fix` 实测生成并手工确认，
#    不是拍脑袋写的。新增方向时必须说明「为什么这一层需要它」。
$allow = @{
    # 顶层装配层：cmd 可以依赖任何 internal
    'cmd'      = @('*')
    # HTTP 适配层：装配并编排，依赖各领域包（实测）
    # + pkg：timex（可取消等待/日期布局）、jsonsafe（map[string]any 安全取值）
    'server'   = @('alerting','auth','httpauth','livecfg','logfmt','metrics','pkg',
                   'pool','prompt','reqlog','session','upstream','usage')
    # 领域层：账号池依赖凭证、日志脱敏，以及 domain 层（四态标注 / 未知跟踪）
    # + pkg：签到日判定与本地日期格式化（timex.Date）
    'pool'     = @('auth','evidence','logfmt','pkg','router','unknown')
    # 运维 agent（ADR-017）：只依赖 domain 层；pool/metrics 的观察面由 cmd/server
    # 装配期闭包注入（依赖倒置），本包不直接 import 它们
    'opsagent' = @('evidence','logfmt','unknown')
    # 出站适配层：依赖凭证、日志脱敏、会话键解析（实测）
    # + growth：实现 growth.Transport + 委托字段（ADR-018，growth 域业务搬出后接线）
    # + pkg：上游重置时间/套餐到期时间格式（timex.DateTimeLayout 单源）
    'upstream' = @('auth','growth','logfmt','pkg','session')
    # 养号活动域（ADR-018 拆出）：只依赖凭证类型（Auth）；transport 由 upstream 注入
    # + pkg：夜猫子窗口的本地日期（timex.Date）
    'growth'   = @('auth','pkg')
    # 会话键派生：依赖 redisstore（粘性绑定持久化）（实测）
    # + pkg：gosafe（后台 GC ticker 的崩溃隔离，2026-11-17；纯叶子原语）
    'session'  = @('pkg','redisstore')
    # 面板：只读运维视图，可依赖领域包但不可反向被依赖（实测）
    # + opsagent：运维 agent 审计/unknown 全量的只读展示（REQ-opsagent 阶段 2）
    # + unknown：unknown 条目的只读列表（registry 全量，同上）
    # + bench：面板 benchmark 摘要端点只读调用评测层（REQ-benchmark G4，bench→reqlog 已收录）
    # + pkg：gosafe（任务中心/自动任务/余额并发拉取的 goroutine 崩溃隔离，2026-11-17）
    'panel'    = @('auth','bench','httpauth','livecfg','logfmt','opsagent','pkg','pool','reqlog',
                   'scheduler','session','unknown','upstream','usage')
    # 调度：依赖凭证、日志、池、上游（实测）
    # + pkg：限速等待（timex.SleepCtx）与每日快照/连登/旅行日期（timex.Date）
    'scheduler'= @('auth','logfmt','pkg','pool','upstream')
    # 热配置：依赖 httpauth（密钥约束校验）（实测）
    'livecfg'  = @('httpauth')
    # 凭证层：依赖日志脱敏（实测）
    'auth'     = @('logfmt')
    # 叶子层：除 pkg 原语外无 internal 依赖（2026-11-02 起 usage/reqlog 用 timex 做日期键）
    'usage'      = @('pkg')
    'reqlog'     = @('pkg')
    'metrics'    = @()
    'logfmt'     = @()
    # 上下文构成分析：叶子包（无 internal 依赖），供 cmd/ctxmap 独立 CLI 使用；
    # 刻意复制 token 估算常量而不依赖 server（2026-12-02）
    'ctxmap'     = @()
    # 网关级 benchmark（REQ-benchmark-2026-10-29）：纯离线评测层，只读 reqlog
    # 归档（脱敏叶子包）+ 自投影快照结构（不 import pool，避免向上依赖）；
    # 被 cmd/bench 装配调用。依赖方向：bench → reqlog（叶子）合法。
    # + pkg：按天聚合的日期键（timex.Date）
    'bench'      = @('pkg','reqlog')
    # 告警外发：webhook body 需按 R2 口径截断完整 UID → 依赖 logfmt（纯脱敏 helper 叶子包）。
    # 2026-10-22 体检 C-2 引入，-Fix 实测生成；无反向依赖风险。
    # + pkg：gosafe（webhook goroutine 的崩溃隔离，2026-11-17）。它和 timex 一样是
    #   纯叶子原语（零 internal 依赖），方向指向叶子 = 向内，不构成上行依赖。
    'alerting'   = @('logfmt','pkg')
    'httpauth'   = @()
    'prompt'     = @()
    # + pkg：gosafe（异步写的崩溃隔离，2026-11-17；纯叶子原语，无反向依赖风险）
    'redisstore' = @('pkg')
    # domain 层（事实四态标记 / unknown 消解）：零 internal 依赖，可被任何层引用
    'evidence'   = @()
    'unknown'    = @()
    # 跨包通用原语层（internal/pkg/*，2026-11-02 代码复用体系）：**纯叶子**，
    # 零 internal 依赖，只依赖标准库。存在的理由是消除「依赖方向禁止互引 → 同函数
    # 各写一份」的复制（server/scheduler 的 sleepCtx 双份是实弹证据）。
    # 纪律：只放与业务语义无关的东西；带业务口径的留在各自领域包。
    'pkg'        = @()
    # 上游提供方静态枚举（ADR-026）：**叶子层**，只描述形状（协议族 / 额度语义），
    # 不带运行态（额度 / 健康 / 冷却仍在 pool）。注册表层已按 2026-11-14 精简删除
    # （从未被生产接线），二期若重建需同步恢复本表条目。
    'provider'   = @()
}

# 取每个包的 import 列表。
#
# 模板走 range 而不是 join：Go 模板的 join 需要字符串字面量参数
# （{{join .Imports ","}}），而 PowerShell 5.1 把参数传给原生命令时会吃掉
# 引号，导致 go 报 "unexpected ',' in operand"。range 版本不需要字面量
# 参数，可安全穿过 PowerShell 的引号处理。
#
# 模板落在 .git/ 下：不入库、不污染工作区；缺失时现场生成。
$deps = @{}
# 分段 Join-Path（不写 '.git\golist.tmpl'）：Linux 上反斜杠不是分隔符，会盖出一个
# 名叫 `.git\golist.tmpl` 的普通文件，污染工作区且 CI 里表现为莫名 untracked。
$tmplFile = Join-Path (Join-Path $repoRoot '.git') 'golist.tmpl'
if (-not (Test-Path $tmplFile)) {
    New-Item -ItemType Directory -Force -Path (Split-Path $tmplFile) | Out-Null
    [System.IO.File]::WriteAllText($tmplFile, '{{.ImportPath}}{{range .Imports}} {{.}}{{end}}' + "`n")
}
$tmpl = (Get-Content $tmplFile -Raw -Encoding UTF8).Trim()

$list = & $goExe list -f $tmpl ./... 2>&1
if ($LASTEXITCODE -ne 0) {
    Write-Host "go list 执行失败：" -ForegroundColor Red
    Write-Host ($list -join "`n")
    exit 2
}

foreach ($line in $list) {
    if (-not $line -or -not $line.Trim()) { continue }
    $fields = $line.Trim() -split '\s+' | Where-Object { $_ }
    if ($fields.Count -lt 1) { continue }
    $deps[$fields[0]] = @($fields | Select-Object -Skip 1)
}

# 归一：yg-gateway/internal/pool -> pool ；yg-gateway/cmd/server -> cmd/server
function Get-Layer($importPath) {
    if ($importPath -eq $module) { return '.' }
    if ($importPath -like "$module/internal/*") {
        $rest = $importPath.Substring("$module/internal/".Length)
        return ($rest -split '/')[0]
    }
    if ($importPath -like "$module/cmd/*") {
        return 'cmd'
    }
    if ($importPath -like "$module/*") {
        return ($importPath.Substring($module.Length + 1) -split '/')[0]
    }
    return $null # 外部包
}

if ($Fix) {
    Write-Host "=== 当前实际 internal 依赖（用于更新白名单）===" -ForegroundColor Cyan
    foreach ($pkg in ($deps.Keys | Sort-Object)) {
        $src = Get-Layer $pkg
        if (-not $src) { continue }
        $targets = @()
        foreach ($imp in $deps[$pkg]) {
            $t = Get-Layer $imp
            if ($t) { $targets += $t }
        }
        $targets = $targets | Sort-Object -Unique
        if ($targets.Count -gt 0) {
            Write-Host ("{0,-12} -> {1}" -f $src, ($targets -join ', '))
        }
    }
    exit 0
}

# 检查
$violations = @()
foreach ($pkg in ($deps.Keys | Sort-Object)) {
    $src = Get-Layer $pkg
    if (-not $src) { continue }

    # 白名单未收录的层：默认拒绝（新包必须显式声明归属）
    if (-not $allow.ContainsKey($src)) {
        $violations += [pscustomobject]@{
            From = $src
            To   = '(层未收录于白名单，请显式声明)'
            Pkg  = $pkg
        }
        continue
    }

    $allowed = $allow[$src]
    foreach ($imp in $deps[$pkg]) {
        $t = Get-Layer $imp
        if (-not $t) { continue }          # 外部包，不管
        if ($t -eq '.') { continue }       # 主模块根，不管
        if ($allowed -contains '*') { continue }
        if ($allowed -notcontains $t) {
            $violations += [pscustomobject]@{
                From = $src
                To   = $t
                Pkg  = $pkg
            }
        }
    }
}

if ($violations.Count -gt 0) {
    Write-Host "❌ 依赖方向违规（$($violations.Count) 处）：" -ForegroundColor Red
    foreach ($v in ($violations | Sort-Object From, To -Unique)) {
        Write-Host ("   违规: {0} -> {1}   (包: {2})" -f $v.From, $v.To, $v.Pkg) -ForegroundColor Yellow
    }
    Write-Host ""
    Write-Host "依赖必须向内流动：domain/contract <- provider <- application <- adapter" -ForegroundColor Gray
    Write-Host "如需新增合法方向，请更新 scripts/check-boundaries.ps1 的白名单并说明理由。" -ForegroundColor Gray
    exit 1
}

Write-Host "✅ 边界检查通过（依赖方向无误）" -ForegroundColor Green
exit 0
