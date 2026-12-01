# check-credits-expiry.ps1 — 积分到期体检（只看 /status，不写任何文件、不打印 key）
#
# 为什么单独一支：本项目定位第 2 条是「养号友好 / 积分不浪费」，但到期信息散在 /status 的四个
# 字段里（credits / credits_expiring / credits_earliest_expiry / credits_earliest_remaining），
# 以前每次都要临时敲一坨命令去算。2026-12-01 实测：池子 10,224、临期 3,308、最早 44.3 小时后
# 开始过期 —— 这种数天天在变，必须一条命令复算，不能靠记忆。
#
# 用法：
#   powershell -NoProfile -File scripts/check-credits-expiry.ps1
#   powershell -NoProfile -File scripts/check-credits-expiry.ps1 -WarnHours 72
#
# 退出码：0 = WarnHours 内没有到期；1 = 有（该动手了）；2 = 判不了（服务/配置读不到 → unknown）
#
# 口径（四态）：
#   余额 / 临期 = **观察**（/status 原值）；「N 小时后到期」= **派生**（服务器字段相减）；
#   某号缺 credits_earliest_expiry = **未知**（不是「不会过期」）。

param(
    [string]$Base = 'http://127.0.0.1:7863',
    [string]$Config = 'D:\yg-gateway\config.json',
    [int]$WarnHours = 48
)

$ErrorActionPreference = 'Stop'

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
        # 非 2xx 也要能读到体（LESSONS L-13：IWR 那条路会读到空串）
        $ex = $_.Exception
        if ($ex.Response) { $resp = $ex.Response; $stream = $resp.GetResponseStream() } else { throw }
    }
    $sr = New-Object System.IO.StreamReader($stream, [Text.Encoding]::UTF8)
    $body = $sr.ReadToEnd()
    $sr.Close()
    if ($resp) { $resp.Close() }
    return ($body | ConvertFrom-Json)
}

if (-not (Test-Path -LiteralPath $Config)) { Write-Output ('配置读不到：' + $Config + '（unknown）'); exit 2 }
$txt = Get-Content -LiteralPath $Config -Raw -Encoding UTF8
$apiKey = ''
if ($txt -match '"api_key"\s*:\s*"([^"]+)"') { $apiKey = $Matches[1] }
if (-not $apiKey) { Write-Output '配置里读不到 api_key（unknown，不当作「没有到期」）'; exit 2 }

try { $st = Get-Json ($Base + '/status') $apiKey } catch {
    Write-Output ('/status 连不上：' + $_.Exception.Message.Split([char]10)[0] + '（unknown）')
    exit 2
}

$accts = @($st.accounts)
if ($accts.Count -eq 0) { Write-Output '/status 没给出 accounts（unknown，不是「没有积分」）'; exit 2 }

$now = Get-Date
Write-Output ('=== 积分到期体检 ===  base=' + $Base + '  时间=' + $now.ToString('yyyy-MM-dd HH:mm:ss') + '  警告阈值=' + $WarnHours + 'h')
Write-Output ''
Write-Output ('{0,-10} {1,8} {2,8} {3,-20} {4,10} {5}' -f '账号', '余额', '临期', '最早到期', '该批额度', '状态')

$total = 0.0
$expiring = 0.0
$earliest = $null
$earliestAcct = ''
$soon = @()
$noExpiryInfo = 0

foreach ($a in $accts) {
    $uid = [string]$a.uid
    $short = if ($uid.Length -ge 8) { $uid.Substring(0, 8) } else { $uid }   # R2：UID 只取前 8 位
    $cr = if ($null -ne $a.credits) { [double]$a.credits } else { $null }
    $ex = if ($null -ne $a.credits_expiring) { [double]$a.credits_expiring } else { $null }
    if ($null -ne $cr) { $total += $cr }
    if ($null -ne $ex) { $expiring += $ex }

    $expText = 'unknown'
    $hours = $null
    if ($a.credits_earliest_expiry) {
        try {
            $e = [datetime]$a.credits_earliest_expiry
            $hours = ($e - $now).TotalHours
            $expText = $e.ToString('MM-dd HH:mm') + '(' + [string]::Format('{0:+0.0;-0.0;0}h', $hours) + ')'
            if (($null -eq $earliest) -or ($e -lt $earliest)) { $earliest = $e; $earliestAcct = $short }
            if ($hours -le $WarnHours) { $soon += ([pscustomobject]@{ uid = $short; hours = $hours; batch = $a.credits_earliest_remaining }) }
        } catch { $expText = 'unknown' }
    } else { $noExpiryInfo++ }

    $state = if ($a.paused -eq $true) { 'paused' } elseif ($a.disabled -eq $true) { 'disabled' } else { 'active' }
    Write-Output ('{0,-10} {1,8} {2,8} {3,-20} {4,10} {5}' -f $short,
        $(if ($null -ne $cr) { $cr } else { 'unknown' }),
        $(if ($null -ne $ex) { $ex } else { 'unknown' }),
        $expText,
        $(if ($null -ne $a.credits_earliest_remaining) { $a.credits_earliest_remaining } else { 'unknown' }),
        $state)
}

Write-Output ''
Write-Output ('合计 余额=' + $total + '  临期=' + $expiring + $(if ($noExpiryInfo -gt 0) { '  缺到期信息的账号=' + $noExpiryInfo + '（unknown）' } else { '' }))
if ($earliest) {
    $eh = ($earliest - $now).TotalHours
    Write-Output ('最早到期=' + $earliest.ToString('yyyy-MM-dd HH:mm') + '（' + [string]::Format('{0:0.0}', $eh) + ' 小时后，账号 ' + $earliestAcct + '）')
} else {
    Write-Output '最早到期=unknown（所有账号都没给到期字段 → 未知，不等于「不会过期」）'
}

if ($soon.Count -gt 0) {
    # 两个数必须都报：`credits_earliest_remaining` 只是「最近那一批」，远小于真正会作废的
    # `credits_expiring` 总额。只报前者会让人误以为「才 69 个 credits，无所谓」。
    $batchSum = 0.0
    foreach ($s in $soon) { if ($null -ne $s.batch) { $batchSum += [double]$s.batch } }
    $soonExpiring = 0.0
    foreach ($s in $soon) {
        $a = @($accts | Where-Object { ([string]$_.uid).StartsWith($s.uid) })[0]
        if ($a -and ($null -ne $a.credits_expiring)) { $soonExpiring += [double]$a.credits_expiring }
    }
    $pctBatch = if ($total -gt 0) { [math]::Round(100.0 * $batchSum / $total, 1) } else { 'unknown' }
    $pctExp = if ($total -gt 0) { [math]::Round(100.0 * $soonExpiring / $total, 1) } else { 'unknown' }
    Write-Output ''
    Write-Output ('[WARN] ' + $WarnHours + ' 小时内有 ' + $soon.Count + ' 个账号开始过期：')
    Write-Output ('       最近一批 = ' + $batchSum + ' credits（占余额 ' + $pctBatch + '%）')
    Write-Output ('       但这些账号的全部临期 = ' + $soonExpiring + ' credits（占余额 ' + $pctExp + '%），会在之后几天陆续作废')
    Write-Output '       要么在这之前把额度用掉（真实任务），要么明确接受作废 —— 它不是 bug，是策略。'
    exit 1
}

Write-Output ''
Write-Output ('[OK] ' + $WarnHours + ' 小时内没有到期批次')
exit 0
