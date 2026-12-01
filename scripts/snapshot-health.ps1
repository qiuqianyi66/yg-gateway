# snapshot-health.ps1 — 每日健康快照：一行一天，攒趋势（写 artifacts/health/daily.csv，不入库）
#
# 为什么需要：/status 与 /metrics 给的是**当下**，而 M1 要判的东西（当日消耗 vs 当日发放、
# 池子健康度趋势、容量余量）本质是**跨天**的。没有落盘的每日一行，就只能靠记忆和手敲命令
# 复算 —— 2026-12-01 一整天里，余额/临期/健康号数这三样我手工算过五六次，每次口径还不一样。
#
# 只读：只 GET /status、/metrics，可选跑一次免费车道探测；不写生产目录、不打印 key。
#
# 用法：
#   powershell -NoProfile -File scripts/snapshot-health.ps1
#   powershell -NoProfile -File scripts/snapshot-health.ps1 -SkipLanes     # 不探免费车道（少 2 次调用）
#
# 退出码：0 = 快照已写入；2 = 判不了（服务/配置读不到，什么都没写 → unknown）
#
# 口径：账号字段与 credit 是**观察**；hours_to_earliest 是**派生**；免费车道数来自探测脚本
# 的判定（探不通就记 unknown，不写 0）。

param(
    [string]$Base = 'http://127.0.0.1:7863',
    [string]$Config = 'D:\yg-gateway\config.json',
    [string]$OutDir = '',
    [switch]$SkipLanes
)

$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
if (-not $OutDir) { $OutDir = Join-Path $repo 'artifacts\health' }
if (-not (Test-Path -LiteralPath $OutDir)) { New-Item -ItemType Directory -Force -Path $OutDir | Out-Null }
$csv = Join-Path $OutDir 'daily.csv'

function Get-Json([string]$url, [string]$key) {
    $req = [System.Net.HttpWebRequest]::Create($url)
    $req.Timeout = 8000
    $req.ReadWriteTimeout = 8000
    if ($key) { $req.Headers['Authorization'] = 'Bearer ' + $key }
    $resp = $null
    $stream = $null
    try {
        $resp = $req.GetResponse()
        $stream = $resp.GetResponseStream()
    } catch [System.Net.WebException] {
        $ex = $_.Exception
        if ($ex.Response) { $resp = $ex.Response; $stream = $resp.GetResponseStream() } else { throw }
    }
    $sr = New-Object System.IO.StreamReader($stream, [Text.Encoding]::UTF8)
    $body = $sr.ReadToEnd()
    $sr.Close()
    if ($resp) { $resp.Close() }
    return ($body | ConvertFrom-Json)
}

function Get-Text([string]$url, [string]$key) {
    $req = [System.Net.HttpWebRequest]::Create($url)
    $req.Timeout = 8000
    $req.ReadWriteTimeout = 8000
    if ($key) { $req.Headers['Authorization'] = 'Bearer ' + $key }
    $resp = $req.GetResponse()
    $sr = New-Object System.IO.StreamReader($resp.GetResponseStream(), [Text.Encoding]::UTF8)
    $body = $sr.ReadToEnd()
    $sr.Close()
    $resp.Close()
    return $body
}

if (-not (Test-Path -LiteralPath $Config)) { Write-Output ('配置读不到：' + $Config + '（unknown）'); exit 2 }
$cfgText = Get-Content -LiteralPath $Config -Raw -Encoding UTF8
$apiKey = ''
if ($cfgText -match '"api_key"\s*:\s*"([^"]+)"') { $apiKey = $Matches[1] }
if (-not $apiKey) { Write-Output '配置里读不到 api_key（unknown）'; exit 2 }

try { $st = Get-Json ($Base + '/status') $apiKey } catch {
    Write-Output ('/status 连不上：' + $_.Exception.Message.Split([char]10)[0] + '（unknown，不写空行）')
    exit 2
}
$accts = @($st.accounts)
if ($accts.Count -eq 0) { Write-Output '/status 没给出 accounts（unknown，不写空行）'; exit 2 }

$disabled = if ($null -ne $st.disabled) { [int]$st.disabled } else { 'unknown' }
$healthy = [int]$st.healthy
$total = [int]$st.total
$paused = @($accts | Where-Object { $_.paused -eq $true }).Count
# 注意：`/status.disabled` 是**顶层聚合计数字段**，2026-12-01 实测它把 paused 也算进去了
# （3 个 paused 号 → disabled=3，而没有任何账号的 disabled 标志为 true）。所以两列不能相加，
# 这里分别记为 disabled_field（原样取顶层）与 paused（按账号标志数）。
$cooling = if ($null -ne $st.cooling) { [int]$st.cooling } else { $null }

$crSum = 0.0
$expSum = 0.0
$earliest = $null
foreach ($a in $accts) {
    if ($null -ne $a.credits) { $crSum += [double]$a.credits }
    if ($null -ne $a.credits_expiring) { $expSum += [double]$a.credits_expiring }
    if ($a.credits_earliest_expiry) {
        try {
            $e = [datetime]$a.credits_earliest_expiry
            if (($null -eq $earliest) -or ($e -lt $earliest)) { $earliest = $e }
        } catch { }
    }
}
$now = Get-Date
$hoursToEarliest = if ($earliest) { [math]::Round(($earliest - $now).TotalHours, 1) } else { $null }

# /metrics 求和（拿不到就记 unknown）
$reqTotal = $null; $tokPrompt = $null; $tokCompletion = $null; $toolCalls = $null
try {
    $m = Get-Text ($Base + '/metrics') $apiKey
    foreach ($ln in ($m -split "`n")) {
        if ($ln -match '^yg_gateway_requests_total\{') { $v = [double]($ln -split '\s+')[-1]; if ($null -eq $reqTotal) { $reqTotal = 0.0 }; $reqTotal += $v }
        elseif ($ln -match '^yg_gateway_tokens_total\{kind="prompt"\}') { $tokPrompt = [double]($ln -split '\s+')[-1] }
        elseif ($ln -match '^yg_gateway_tokens_total\{kind="completion"\}') { $tokCompletion = [double]($ln -split '\s+')[-1] }
        elseif ($ln -match '^yg_gateway_tool_calls_total\{') { $v = [double]($ln -split '\s+')[-1]; if ($null -eq $toolCalls) { $toolCalls = 0.0 }; $toolCalls += $v }
    }
} catch { }

$lanes = 'unknown'
if (-not $SkipLanes) {
    try {
        $laneOut = & powershell -NoProfile -File (Join-Path $PSScriptRoot 'check-free-models.ps1') 2>&1
        $hit = @($laneOut | Select-String -Pattern '可用零积分车道 (\d+) 条')
        if ($hit.Count -gt 0) { $lanes = $Matches[1] }
        if ($hit.Count -gt 0 -and $hit[0].Line -match '可用零积分车道 (\d+) 条') { $lanes = $matches[1] }
    } catch { $lanes = 'unknown' }
}

$row = @(
    $now.ToString('yyyy-MM-dd HH:mm'),
    $healthy, $total, $paused, $disabled,
    $(if ($null -ne $cooling) { $cooling } else { 'unknown' }),
    $crSum, $expSum,
    $(if ($hoursToEarliest -ne $null) { $hoursToEarliest } else { 'unknown' }),
    $(if ($null -ne $reqTotal) { $reqTotal } else { 'unknown' }),
    $(if ($null -ne $tokPrompt) { $tokPrompt } else { 'unknown' }),
    $(if ($null -ne $tokCompletion) { $tokCompletion } else { 'unknown' }),
    $(if ($null -ne $toolCalls) { $toolCalls } else { 'unknown' }),
    $lanes
) -join ','

if (-not (Test-Path -LiteralPath $csv)) {
    $header = 'ts,healthy,total,paused,disabled_field,cooling,credits_sum,credits_expiring,hours_to_earliest,requests_total,tokens_prompt,tokens_completion,tool_calls,free_lanes'
    [IO.File]::WriteAllText($csv, $header + "`n", (New-Object System.Text.UTF8Encoding($false)))
}
[IO.File]::AppendAllText($csv, $row + "`n", (New-Object System.Text.UTF8Encoding($false)))

Write-Output ('快照已写入 ' + $csv)
Write-Output ('  healthy=' + $healthy + '/' + $total + ' paused=' + $paused + ' disabled=' + $disabled +
    ' 余额=' + $crSum + ' 临期=' + $expSum +
    ' 最早到期=' + $(if ($earliest) { $earliest.ToString('MM-dd HH:mm') + '（' + $hoursToEarliest + 'h）' } else { 'unknown' }) +
    ' 免费车道=' + $lanes)
exit 0
