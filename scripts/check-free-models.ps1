# check-free-models.ps1 — 找出「此刻真正可用的零积分车道」（P1-3）
#
# 为什么需要：2026-12-01 回归时默认模型 `cn:hy3 ×0` 突然变成 `400 model_forbidden`
# （上游下线），脚本静默回退到付费模型，一轮回归白烧约 12 credits。而且 `/v1/models` 里
# 标 `×0` 的模型**不等于可用**：`cn:hy4flash-free ×0` 是 200 + `finish_reason=length` +
# `content=""`（空回答），拿它做健康基线会把「空回答」判成通过。
# 所以「免费车道」必须实测三件事：HTTP 200、content 非空、积分 Δ0。
#
# 用法：
#   powershell -NoProfile -File scripts/check-free-models.ps1
#   powershell -NoProfile -File scripts/check-free-models.ps1 -AllowPaid      # 未标倍率的也照测（可能花钱）
#   powershell -NoProfile -File scripts/check-free-models.ps1 -Report artifacts\manual-tests\free-models.md
#
# 退出码：0 = 至少一条可用免费车道　1 = 没有可用车道（要人看）　2 = 判不了（服务不可达/配置读不到）
#
# 纪律：不打印 api_key（R1）；候选只测一发小请求（max_tokens 16）；
# **一旦发现某候选真的扣积分就立刻停测后面的**（防止把"未标倍率"的模型跑成账单），
# 除非显式 -AllowPaid。

param(
    [string]$Base = 'http://127.0.0.1:7863',
    [string]$Config = 'D:\yg-gateway\config.json',
    [int]$MaxTokens = 512,
    [switch]$AllowPaid,
    [string]$Report = '',
    [string]$Filter = '',
    [string]$LogDir = 'D:\yg-gateway\data\request-logs'
)

$ErrorActionPreference = 'Stop'

function Get-Http([string]$uri, [hashtable]$headers, [int]$timeoutSec = 20, [string]$method = 'GET', [string]$body = '') {
    $p = @{ Uri = $uri; Headers = $headers; UseBasicParsing = $true; TimeoutSec = $timeoutSec; Method = $method }
    # 请求体同样必须 UTF-8 编码：PS 5.1 传字符串时按 ANSI 编码，中文 prompt 与 `×` 会变成
    # `?`（实测 requirement log 里留下 `cn:glm-5.2 ?0.79`），既破坏模型名也让记账无法比对。
    if ($body) { $p.Body = [Text.Encoding]::UTF8.GetBytes($body); $p.ContentType = 'application/json; charset=utf-8' }
    try {
        $r = Invoke-WebRequest @p
        # 必须按 UTF-8 重新解码：PS 5.1 的 Invoke-WebRequest 在响应缺 charset 时按 ISO-8859-1 解码，
        # 于是 `×`(U+00D7) 变成两个字符 Ã—（实测码点 195,151 vs reqlog 的 215）→
        # 拿它去和 reqlog 的 model 比对永远不相等，记账全部回落成 0。
        $txt = ''
        try { $txt = [Text.Encoding]::UTF8.GetString($r.RawContentStream.ToArray()) } catch { $txt = [string]$r.Content }
        return [pscustomobject]@{ StatusCode = [int]$r.StatusCode; Content = $txt }
    } catch {
        $resp = $_.Exception.Response
        if (-not $resp) { throw }
        $text = ''
        try { $sr = New-Object System.IO.StreamReader($resp.GetResponseStream()); $text = $sr.ReadToEnd(); $sr.Close() } catch { }
        return [pscustomobject]@{ StatusCode = [int]$resp.StatusCode; Content = $text }
    }
}

if (-not (Test-Path -LiteralPath $Config)) { Write-Output ('配置读不到：' + $Config); exit 2 }
$cfg = Get-Content -LiteralPath $Config -Raw -Encoding UTF8 | ConvertFrom-Json
$apiKey = [string]$cfg.api_key
if (-not $apiKey -and $cfg.api_keys) { $apiKey = [string]@($cfg.api_keys)[0].key }
if (-not $apiKey) { Write-Output '取不到下游 key（config 里没有 api_key / api_keys）'; exit 2 }
$h = @{ Authorization = ('Bearer ' + $apiKey); 'Content-Type' = 'application/json' }

# /status 的 credits 是**拉取快照**：连发请求时前后差值常为 0（2026-12-01 实测：
# 一轮 20 次探测 reqlog 记了 ~1.4 credits，/status 前后差 0；30s 后才变成 10300）。
# 所以「扣不扣积分」必须读**请求级**账本 reqlog 的 credit 字段：
#   credit 为空 → 免费模型不计费（free）；数值 → 实际扣了多少；取不到 → unknown（不写 0）。
function Get-ReqCredit([string]$logDir, [string]$model, [datetime]$since, [int]$timeoutMs = 2000) {
    $f = Join-Path $logDir ('requests-' + (Get-Date -Format 'yyyy-MM-dd') + '.jsonl')
    if (-not (Test-Path -LiteralPath $f)) { return 'unknown' }
    $deadline = (Get-Date).AddMilliseconds($timeoutMs)
    while ((Get-Date) -lt $deadline) {
        $hit = $null
        # 两个坑一起避：① reqlog 是 UTF-8，PS 5.1 的 Get-Content 默认按 ANSI(GBK) 解码 →
        #   `×` 变乱码、模型名永不匹配；② 网关持有写句柄，Get-Content/ReadAllLines 会直接抛
        #   「being used by another process」（实测）。所以用 FileStream **共享读** + 显式 UTF8。
        $lines = @()
        try {
            $fs = [IO.File]::Open($f, 'Open', 'Read', 'ReadWrite')
            try {
                $sr = New-Object System.IO.StreamReader($fs, [Text.Encoding]::UTF8)
                $txt = $sr.ReadToEnd()
            } finally { $sr.Close(); $fs.Close() }
            $lines = @($txt -split "`n" | Where-Object { $_.Trim() } | Select-Object -Last 20)
        } catch { $lines = @() }
        foreach ($ln in $lines) {
            try { $o = $ln | ConvertFrom-Json } catch { continue }
            if (-not $o.model -or ([string]$o.model) -ne $model) { continue }
            try { $t = [datetime]$o.time } catch { continue }
            if ($t -lt $since) { continue }
            $hit = $o
        }
        if ($hit) {
            if ($null -eq $hit.credit) { return 'free' }
            return [double]$hit.credit
        }
        Start-Sleep -Milliseconds 150
    }
    return 'unknown'
}

function Get-Credits {
    try {
        $j = (Get-Http ($Base + '/status') @{ Authorization = ('Bearer ' + $apiKey) } 15).Content | ConvertFrom-Json
        $vals = @($j.accounts | ForEach-Object { $_.credits })
        if ($vals.Count -eq 0) { return $null }
        if (@($vals | Where-Object { $null -eq $_ }).Count -gt 0) { return $null }
        $sum = 0.0
        foreach ($v in $vals) { $sum += [double]$v }
        return $sum
    } catch { return $null }
}

try {
    $modelsResp = Get-Http ($Base + '/v1/models') @{ Authorization = ('Bearer ' + $apiKey) } 25
} catch {
    Write-Output ('/v1/models 连不上：' + $_.Exception.Message.Split([char]10)[0])
    exit 2
}
if ($modelsResp.StatusCode -ne 200) { Write-Output ('/v1/models HTTP ' + $modelsResp.StatusCode + '：判不了'); exit 2 }

$ids = @((($modelsResp.Content | ConvertFrom-Json).data) | ForEach-Object { $_.id })
Write-Output ('模型总数 ' + $ids.Count + '；开始筛零积分候选（每发 max_tokens=' + $MaxTokens + '）')

# 候选：显式 ×0，或**没有倍率标注**（倍率未知 —— 未知不是免费，所以要么实测要么跳过）
# 模型 id 里带 `×`（U+00D7）与倍率，命令行传非 ASCII 会被代码页吃掉（实测 5.1 下静默不匹配），
# 所以 -Filter 只按 **× 之前的 ASCII 段** 做包含匹配：-Filter "glm-5.2,wb-lite" 即可定向复测。
function AsciiKey([string]$s) { return (($s -split '×')[0]).Trim() }

if ($Filter) {
    $want = @($Filter -split ',' | ForEach-Object { $_.Trim() } | Where-Object { $_ })
    $candidates = @($ids | Where-Object { $k = AsciiKey $_; @($want | Where-Object { $k -like ('*' + $_ + '*') }).Count -gt 0 })
    if ($candidates.Count -eq 0) { Write-Output ('-Filter 没匹配到任何模型：' + $Filter); exit 2 }
} else {
    $candidates = @($ids | Where-Object { $_ -match '×0(\.0+)?$' -or $_ -notmatch '×' })
}
if ($candidates.Count -eq 0) { Write-Output '没有 ×0 也没有未标倍率的模型（都明码收费）'; exit 1 }

$rows = @()
$hitPaid = $false
foreach ($m in $candidates) {
    if ($hitPaid -and -not $AllowPaid) {
        $rows += [pscustomobject]@{ model = $m; http = '-'; finish = '-'; chars = '-'; delta = '-'; verdict = '未测（前一个候选计费，已熔断）' }
        continue
    }
    $b0 = Get-Credits
    $since = (Get-Date)
    $body = @{ model = $m; messages = @(@{ role = 'user'; content = '说"ok"' }); max_tokens = $MaxTokens } | ConvertTo-Json -Depth 5 -Compress
    $http = '-'; $finish = '-'; $chars = '-'; $err = ''
    try {
        $r = Get-Http ($Base + '/v1/chat/completions') $h 90 'POST' $body
        $http = $r.StatusCode
        if ($r.StatusCode -eq 200) {
            $j = $r.Content | ConvertFrom-Json
            $finish = [string]$j.choices[0].finish_reason
            $c = [string]$j.choices[0].message.content
            $chars = $c.Length
        } else {
            $err = ($r.Content -replace '\s+', ' ')
            if ($err.Length -gt 90) { $err = $err.Substring(0, 90) }
        }
    } catch {
        $err = $_.Exception.Message.Split([char]10)[0]
    }
    # reqlog 是**请求完成后**才写的：起点从返回时刻往前留 3s（覆盖写盘延迟），窗口给 6s
    # reqlog 的 `time` 是**请求开始**时刻（实测单请求 8~12s），所以起点必须是请求前；
    # 等待窗口从「请求返回后」起算 6s 足够（日志在响应写完后落盘）。
    $delta = Get-ReqCredit $LogDir $m $since.AddSeconds(-2) 6000
    if ($delta -eq 'unknown') {
        # 回落：/status 差值（已知滞后，只能当参考）
        $b1 = Get-Credits
        if (($null -ne $b0) -and ($null -ne $b1)) { $delta = [double]$b0 - [double]$b1 }
    }
    # 熔断只在「自动候选」时生效：-Filter 是用户点名要测的模型，不该被前一个的计费挡掉。
    if ((-not $Filter) -and ($delta -ne 'unknown') -and ($delta -ne 'free') -and ([double]$delta -gt 0)) { $hitPaid = $true }
    $verdict = if ($http -ne 200) { '不可用' } elseif ($chars -eq 0) { '空回答（200 但 content 空）' } elseif ($delta -eq 'free') { '可用 · 免费不计费' } elseif ($delta -eq 'unknown') { '可用 · 积分未知' } elseif ([double]$delta -eq 0) { '可用 · 零积分' } else { ('可用 · 但扣积分 ' + $delta) }
    $rows += [pscustomobject]@{ model = $m; http = $http; finish = $finish; chars = $chars; delta = $delta; verdict = $verdict }
    Write-Output ('  [' + $m + '] http=' + $http + ' finish=' + $finish + ' chars=' + $chars + ' Δ=' + $delta + ' → ' + $verdict + $(if ($err) { '  err=' + $err } else { '' }))
    Start-Sleep -Milliseconds 300
}

$free = @($rows | Where-Object { $_.verdict -eq '可用 · 零积分' -or $_.verdict -eq '可用 · 免费不计费' })
Write-Output ''
Write-Output ('可用零积分车道 ' + $free.Count + ' 条：' + ($free.model -join ', '))
$empty = @($rows | Where-Object { $_.verdict -like '空回答*' })
if ($empty.Count -gt 0) { Write-Output ('空回答车道 ' + $empty.Count + ' 条（可作 P0-2 空回答检测的复现样本）：' + ($empty.model -join ', ')) }

if ($Report) {
    $dir = Split-Path -Parent $Report
    if ($dir -and -not (Test-Path -LiteralPath $dir)) { $null = New-Item -ItemType Directory -Path $dir -Force }
    $md = @('# 免费车道实测', '', ('时间：' + (Get-Date -Format 'yyyy-MM-dd HH:mm:ss') + '　base：' + $Base), '',
        '| 模型 | HTTP | finish_reason | content 字符 | Δ积分 | 判读 |', '|---|---|---|---|---|---|')
    foreach ($r in $rows) { $md += ('| ' + $r.model + ' | ' + $r.http + ' | ' + $r.finish + ' | ' + $r.chars + ' | ' + $r.delta + ' | ' + $r.verdict + ' |') }
    $md += ''
    $md += ('可用零积分：' + $(if ($free.Count) { ($free.model -join ', ') } else { '（无）' }))
    [IO.File]::WriteAllText($Report, (($md -join "`n") + "`n"), (New-Object System.Text.UTF8Encoding($false)))
    Write-Output ('报告：' + $Report)
}

if ($free.Count -gt 0) { exit 0 }
exit 1
