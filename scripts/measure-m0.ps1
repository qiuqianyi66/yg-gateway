# measure-m0.ps1 — M0 十任务测量（完成率 + 积分消耗），一条命令出报告。
#
# 为什么单独一支脚本：M0 的判据是两个数——完成率（验收命令真跑过）和积分消耗（早于
# 到期日前扣完）。手敲 10 次 curl 再手抄结果，既记不住「积分前后各多少」，也容易把
# 「模型说了句像成功的话」当成完成。这里把两件事都变成机器判据：
#   完成 = 该任务的 verify 命令退出码 0（不是模型自述成功）；
#   消耗 = /status 的 credits 总和前后差值（拿不到就写 unknown，不写 0）。
#
# **本脚本不生成任务**：没有 tasks.json 就拒绝运行（exit 2）。任务清单必须由用户给，
# 拿假任务凑数会把 M0 变成假绿——那比不测更糟（见 docs/HANDOFF-2026-12-01.md U2）。
#
# 用法：
#   powershell -NoProfile -File scripts/measure-m0.ps1 -Tasks <tasks.json>
#   powershell -NoProfile -File scripts/measure-m0.ps1 -Tasks <tasks.json> -DryRun
#
# tasks.json（数组，每项四个字段，缺一个就整体拒绝）：
#   [
#     { "id": "T1", "title": "给 X 加一行校验", "prompt": "……完整指令（原样发给模型）……",
#       "verify": "go test ./internal/pool/ -run TestX -count=1", "model": "可选，缺省用 -Model" }
#   ]
#
# 退出码：0 = 报告已产出（不代表 M0 达标，达标看报告里的判据）
#         2 = 前置不满足（tasks.json 缺失/字段不全/服务不可达）
#         3 = 中途上游失败但报告仍产出（逐条记 error，不吞）

param(
    [Parameter(Mandatory = $true)][string]$Tasks,
    [string]$Base = 'http://127.0.0.1:7863',
    [string]$Config = 'D:\yg-gateway\config.json',
    [string]$Model = 'cn:minimax-m3.1-flash',
    [int]$MaxTokens = 2048,
    [int]$TimeoutSec = 180,
    [int]$Budget = 1845,
    [string]$OutDir = '',
    [string]$LogDir = 'D:\yg-gateway\data\request-logs',
    [switch]$DryRun
)

$ErrorActionPreference = 'Stop'

if (-not (Test-Path -LiteralPath $Tasks)) {
    Write-Output ("tasks.json 不存在：" + $Tasks)
    Write-Output '任务清单必须由用户提供（10 个真实任务 + 每条的验收命令）。脚本不编任务。'
    exit 2
}

$list = Get-Content -LiteralPath $Tasks -Raw -Encoding UTF8 | ConvertFrom-Json
if ($null -eq $list) { Write-Output 'tasks.json 不是数组'; exit 2 }
$items = @($list)
if ($items.Count -eq 0) { Write-Output 'tasks.json 是空数组：没有任务就没有 M0（不补假任务）'; exit 2 }

$bad = @()
foreach ($t in $items) {
    foreach ($f in @('id', 'title', 'prompt', 'verify')) {
        if (-not $t.$f) { $bad += ($t.id + ' 缺字段 ' + $f) }
    }
}
if ($bad.Count -gt 0) {
    Write-Output 'tasks.json 不合格，整体拒绝：'
    $bad | ForEach-Object { Write-Output ('  - ' + $_) }
    exit 2
}

# 恒真验收守卫：`cmd /c exit 0` / `echo ...` / `true` 这类命令永远退出 0，
# 用它当 verify 等于没有判据 —— M0 会变成假绿（交接单最忌的形态）。
# 策略：逐条告警；**全部**都是恒真则整体拒绝（那说明这份清单没有可判定的验收）。
function Test-TrivialVerify([string]$cmd) {
    if (-not $cmd) { return $false }
    $c = $cmd.Trim()
    $patterns = @(
        '^\s*(cmd\s*/\s*c\s+)?exit\s+0\s*$',
        '^\s*(exit\s+/b\s+0)\s*$',
        '^\s*echo\b[^;|]*$',
        '^\s*(true|:)\s*$',
        '^\s*write-output\b[^;|]*$'
    )
    foreach ($p in $patterns) { if ($c -imatch $p) { return $true } }
    return $false
}
$trivial = @()
foreach ($t in $items) { if (Test-TrivialVerify ([string]$t.verify)) { $trivial += [string]$t.id } }
if ($trivial.Count -gt 0) {
    Write-Output ('⚠️ 恒真验收（退出码永远 0，判据无效）：' + ($trivial -join ', '))
    Write-Output '   把 verify 改成真正能判失败的命令（例：校验产物内容、跑测试、比对字段）。'
    if ($trivial.Count -eq $items.Count) {
        Write-Output '   全部任务都是恒真验收 → 整体拒绝：这份清单没有可判定的完成标准。'
        exit 2
    }
}

# 取下游 key（只在内存里用，不打印——R1）
$apiKey = ''
if (Test-Path -LiteralPath $Config) {
    $cfg = Get-Content -LiteralPath $Config -Raw -Encoding UTF8 | ConvertFrom-Json
    $apiKey = [string]$cfg.api_key
    if (-not $apiKey -and $cfg.api_keys) { $apiKey = [string]@($cfg.api_keys)[0].key }
}
if (-not $apiKey) { Write-Output ('读不到下游 key：' + $Config); exit 2 }

$headers = @{ Authorization = ('Bearer ' + $apiKey); 'Content-Type' = 'application/json' }

# 积分总和：拿不到就是 unknown（-1），绝不当 0，否则「消耗 0」会被误读成免费。
function Get-CreditsTotal {
    try {
        $r = Invoke-WebRequest -Uri ($Base + '/status') -Headers $headers -UseBasicParsing -TimeoutSec 15
        $j = $r.Content | ConvertFrom-Json
        $vals = @($j.accounts | ForEach-Object { $_.credits })
        if ($vals.Count -eq 0) { return $null }
        if (@($vals | Where-Object { $null -eq $_ }).Count -gt 0) { return $null }
        $sum = 0
        foreach ($v in $vals) { $sum += [double]$v }
        return $sum
    } catch { return $null }
}

# 请求级记账：/status 的 credits 是**拉取快照**，连发时会滞后（2026-12-01 实测：一轮消耗 1.4
# credits，前后差却是 0，30s 后才更新）。所以单任务的消耗必须读 reqlog 的 credit 字段：
#   null → 免费模型不计费（free）；数值 → 实际扣除；取不到 → unknown（不写 0）。
# 两个读取坑一起避：reqlog 是 UTF-8（PS 5.1 Get-Content 默认 ANSI 会乱码），且网关持有写句柄
# （ReadAllLines 直接抛 being used by another process）→ 用 FileStream 共享读 + 显式 UTF8。
function Get-ReqCredit([string]$logDir, [string]$model, [datetime]$since, [int]$timeoutMs = 15000) {
    $f = Join-Path $logDir ('requests-' + (Get-Date -Format 'yyyy-MM-dd') + '.jsonl')
    if (-not (Test-Path -LiteralPath $f)) { return 'unknown' }
    $deadline = (Get-Date).AddMilliseconds($timeoutMs)
    while ((Get-Date) -lt $deadline) {
        $lines = @()
        try {
            $fs = [IO.File]::Open($f, 'Open', 'Read', 'ReadWrite')
            try {
                $sr = New-Object System.IO.StreamReader($fs, [Text.Encoding]::UTF8)
                $txt = $sr.ReadToEnd()
            } finally { $sr.Close(); $fs.Close() }
            $lines = @($txt -split "`n" | Where-Object { $_.Trim() } | Select-Object -Last 40)
        } catch { $lines = @() }
        $hit = $null
        foreach ($ln in $lines) {
            try { $o = $ln | ConvertFrom-Json } catch { continue }
            if (-not $o.model -or ([string]$o.model) -ne $model) { continue }
            try { $tt = [datetime]$o.time } catch { continue }
            if ($tt -lt $since) { continue }
            $hit = $o
        }
        if ($hit) {
            if ($null -eq $hit.credit) { return 'free' }
            return [double]$hit.credit
        }
        Start-Sleep -Milliseconds 200
    }
    return 'unknown'
}

$stamp = Get-Date -Format 'yyyyMMdd-HHmmss'
if (-not $OutDir) { $OutDir = Join-Path (Join-Path (Get-Location) 'artifacts\manual-tests') ('m0-' + $stamp) }
if (-not (Test-Path -LiteralPath $OutDir)) { $null = New-Item -ItemType Directory -Path $OutDir -Force }

Write-Output ('=== M0 测量 ===  任务 ' + $items.Count + ' 条  模型 ' + $Model + '  预算 ' + $Budget + ' credits')
Write-Output ('输出目录：' + $OutDir)

$c0 = Get-CreditsTotal
if ($null -eq $c0) { Write-Output '  起点积分：unknown（/status 未给出全部账号 credits）' }
else { Write-Output ('  起点积分：' + $c0) }

if ($DryRun) {
    Write-Output '  -DryRun：只校验任务清单与服务可达，不发请求、不跑验收'
    foreach ($t in $items) { Write-Output ('  [' + $t.id + '] ' + $t.title + '  → 验收：' + $t.verify) }
    exit 0
}

$results = @()
$upstreamFail = 0
$i = 0
foreach ($t in $items) {
    $i++
    $one = [ordered]@{
        id = $t.id; title = $t.title; verify = [string]$t.verify; model = $Model
        verify_exit = $null; verify_tail = ''; http = $null; error = ''
        credits_before = $null; credits_after = $null; credits_delta = $null; req_credit = $null
        elapsed_ms = $null; content_chars = 0; out_file = ''
    }
    if ($t.model) { $one.model = [string]$t.model }

    $one.credits_before = Get-CreditsTotal
    Write-Output ('--- [' + $t.id + '/' + $items.Count + '] ' + $t.title)
    $since = (Get-Date)

    $body = @{ model = $one.model; messages = @(@{ role = 'user'; content = [string]$t.prompt }); max_tokens = $MaxTokens; stream = $false } | ConvertTo-Json -Depth 6 -Compress
    $sw = [Diagnostics.Stopwatch]::StartNew()
    $content = ''
    try {
        # UTF-8 三连坑（2026-12-01 实测）：① 请求体传字符串时 PS 5.1 按 ANSI 编码，中文 prompt 会变 `?`；
        # ② 响应缺 charset 时 Invoke-WebRequest 按 ISO-8859-1 解码，中文回答变乱码（报告不可信）。
        $r = Invoke-WebRequest -Uri ($Base + '/v1/chat/completions') -Method Post -Headers $headers `
            -Body ([Text.Encoding]::UTF8.GetBytes($body)) -ContentType 'application/json; charset=utf-8' `
            -UseBasicParsing -TimeoutSec $TimeoutSec
        $one.http = $r.StatusCode
        $respText = ''
        try { $respText = [Text.Encoding]::UTF8.GetString($r.RawContentStream.ToArray()) } catch { $respText = [string]$r.Content }
        $j = $respText | ConvertFrom-Json
        $content = [string]$j.choices[0].message.content
        $one.content_chars = $content.Length
    } catch {
        $resp = $_.Exception.Response
        if ($resp) { $one.http = [int]$resp.StatusCode }
        $one.error = $_.Exception.Message
        $upstreamFail++
        Write-Output ('  HTTP 失败：' + $one.http + ' ' + $one.error)
    }
    $sw.Stop()
    $one.elapsed_ms = [int]$sw.ElapsedMilliseconds

    if ($content) {
        $one.out_file = Join-Path $OutDir ($t.id + '.answer.md')
        [IO.File]::WriteAllText($one.out_file, ("# " + $t.title + "`n`n" + $content + "`n"),
            (New-Object System.Text.UTF8Encoding($false)))
    }

    # 验收：机器判据只看退出码。**不看模型自述**——「我改好了」不算完成。
    if ($t.verify) {
        # 占位符替换：模型只能返回文本、不能自己建文件，所以「真任务型」验收往往要指向
        # 本次运行的产物。支持 {out}=输出目录、{id}=任务 id、{answer}=该任务的答案文件。
        $vCmd = [string]$t.verify
        $vCmd = $vCmd.Replace('{out}', $OutDir).Replace('{id}', [string]$t.id).Replace('{answer}', [string]$one.out_file)
        $vOut = & powershell -NoProfile -Command $vCmd 2>&1
        $one.verify_exit = $LASTEXITCODE
        $tail = @($vOut | Select-Object -Last 8) -join "`n"
        $one.verify_tail = $tail
        Write-Output ('  验收退出码：' + $one.verify_exit + $(if ($one.verify_exit -eq 0) { '（完成）' } else { '（未完成）' }))
    }

    # 主账：请求级（reqlog）。reqlog 的 time 是**请求开始**时刻，故起点取请求前、窗口给 15s。
    $one.req_credit = Get-ReqCredit $LogDir $one.model $since.AddSeconds(-2) 15000
    $one.credits_after = Get-CreditsTotal
    if (($null -ne $one.credits_before) -and ($null -ne $one.credits_after)) {
        $one.credits_delta = [double]$one.credits_before - [double]$one.credits_after
    }
    $crText = if ($one.req_credit -eq 'free') { '免费不计费' } elseif ($one.req_credit -eq 'unknown') { 'unknown（reqlog 未记到，不写 0）' } else { [string]$one.req_credit }
    $deltaText = if ($null -ne $one.credits_delta) { [string]$one.credits_delta } else { 'unknown' }
    Write-Output ('  积分（请求级）：' + $crText + '　/status 快照Δ：' + $deltaText + '（快照会滞后，仅参考）')
    $results += [pscustomobject]$one
}

$c1 = Get-CreditsTotal
$done = @($results | Where-Object { $_.verify_exit -eq 0 }).Count
# 总消耗以**请求级账本**为准：数值求和；免费任务记 0；unknown 单独计数（不混进求和，也不当 0）
$spent = 0.0
$unknownCredit = 0
foreach ($r in $results) {
    if ($r.req_credit -eq 'free') { continue }
    elseif ($r.req_credit -eq 'unknown' -or $null -eq $r.req_credit) { $unknownCredit++ }
    else { $spent += [double]$r.req_credit }
}
$spentText = if ($unknownCredit -gt 0) { ([string]$spent + '（另有 ' + $unknownCredit + ' 条 unknown，未计入）') } else { [string]$spent }
# /status 前后差：只能当参考（快照会滞后，实测可差出一整轮）
$spentSnapshot = $null
if (($null -ne $c0) -and ($null -ne $c1)) { $spentSnapshot = [double]$c0 - [double]$c1 }
$rate = [math]::Round(100.0 * $done / $items.Count, 1)

# 判据（docs/HANDOFF-2026-12-01.md U2）：≥6/10 且总消耗 ≤ 预算 → 达标；=5/10 补测；≤4/10 退回供给侧
# 判据只对「10 条」成立：条数不是 10 就明确写 n/a 并说明，绝不拿 3 条算出「退回供给侧」
# 这种结论——那是把不同分母的数字混读（本仓最忌讳的假绿/假红）。
$verdict = 'n/a（非 10 条，M0 判据不适用）'
if ($items.Count -ne 10) {
    $verdict = 'n/a（本次 ' + $items.Count + ' 条；M0 判据只在 10 条时成立）'
} elseif ($done -ge 6) { $verdict = 'pass' }
elseif ($done -eq 5) { $verdict = 'retest' }
else { $verdict = 'rollback-supply' }

$md = New-Object System.Collections.Generic.List[string]
$md.Add('# M0 十任务测量报告')
$md.Add('')
$md.Add('时间：' + (Get-Date -Format 'yyyy-MM-dd HH:mm:ss') + '　目标：' + $Base + '　模型缺省：' + $Model)
$md.Add('')
$md.Add('| 指标 | 值 |')
$md.Add('|---|---|')
$md.Add('| 任务数 | ' + $items.Count + ' |')
$md.Add('| 完成（验收退出码 0） | ' + $done + ' |')
$md.Add('| 完成率 | ' + $rate + '% |')
$md.Add('| 积分消耗（请求级账本） | ' + $spentText + ' / 预算 ' + $Budget + ' |')
$md.Add('| 积分消耗（/status 快照差，仅参考） | ' + $(if ($null -ne $spentSnapshot) { $spentSnapshot } else { 'unknown' }) + ' |')
$md.Add('| 上游失败条数 | ' + $upstreamFail + ' |')
$md.Add('| 判据结论 | ' + $verdict + $(if ($items.Count -eq 10) { '（≥6 达标 / 5 补测 / ≤4 退回供给侧）' } else { '' }) + ' |')
$md.Add('')
$md.Add('| id | 标题 | HTTP | 验收退出码 | 积分（请求级） | 耗时ms | 字符数 |')
$md.Add('|---|---|---|---|---|---|---|')
foreach ($r in $results) {
    $d = if ($r.req_credit -eq 'free') { '免费' } elseif ($r.req_credit -eq 'unknown' -or $null -eq $r.req_credit) { 'unknown' } else { $r.req_credit }
    $md.Add('| ' + $r.id + ' | ' + $r.title + ' | ' + $r.http + ' | ' + $r.verify_exit + ' | ' + $d + ' | ' + $r.elapsed_ms + ' | ' + $r.content_chars + ' |')
}
$md.Add('')
$md.Add('## 逐条验收输出（末 8 行）')
foreach ($r in $results) {
    $md.Add('')
    $md.Add('### ' + $r.id + '　' + $r.title)
    $md.Add('验收命令：`' + $r.verify + '`　退出码：' + $r.verify_exit)
    if ($r.error) { $md.Add('上游错误：' + $r.error) }
    if ($r.out_file) { $md.Add('模型输出：' + $r.out_file) }
    $md.Add('```')
    $md.Add([string]$r.verify_tail)
    $md.Add('```')
}
$rep = Join-Path $OutDir 'report.md'
[IO.File]::WriteAllText($rep, (($md -join "`n") + "`n"), (New-Object System.Text.UTF8Encoding($false)))
$results | ConvertTo-Json -Depth 6 | ForEach-Object { [IO.File]::WriteAllText((Join-Path $OutDir 'results.json'), $_, (New-Object System.Text.UTF8Encoding($false))) }

Write-Output ''
Write-Output ('完成率 ' + $done + '/' + $items.Count + '（' + $rate + '%）　积分消耗（请求级）' + $spentText + '　判据：' + $verdict)
Write-Output ('报告：' + $rep)

if ($upstreamFail -gt 0) { exit 3 }
exit 0
