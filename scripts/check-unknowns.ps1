# check-unknowns.ps1 — 把「未消解 unknown」摊开（含 requires / revision），并与 /metrics 对账
#
# 为什么单独一支：/metrics 只给一个 gauge `yg_gateway_unknowns_open 3` —— 一个数字看不出
# 「不知道什么、需要什么才能知道」。而本项目把 unknown 当一等公民：登记必须带 requires，
# 且带 revision，消解只能靠合格观察。真正的内容在 `/panel/api/opsagent/status` 的
# `unknowns_open[]` 里（2026-12-01 实测 3 条，全是「某号某模型成本 tier 未定」）。
#
# 用法：
#   powershell -NoProfile -File scripts/check-unknowns.ps1
#   powershell -NoProfile -File scripts/check-unknowns.ps1 -FailOnOpen   # 有 open unknown 就 exit 1
#
# 退出码：0 = 端点可读（**有 open unknown 也算 0**：按项目纪律 unknown 是信号不是故障）；
#         1 = 有 open unknown 且指定 -FailOnOpen；
#         2 = 判不了（配置/服务/字段缺失 → unknown，**绝不写成「0 个」**）。
#
# 口径：unknowns_open[] 与 requires = 观察（服务端登记原值）；gauge 对账 = 派生（两处计数比对）。

param(
    [string]$Base = 'http://127.0.0.1:7863',
    [string]$Config = 'D:\yg-gateway\config.json',
    [switch]$FailOnOpen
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

try { $st = Get-Json ($Base + '/panel/api/opsagent/status') $apiKey } catch {
    Write-Output ('opsagent/status 读不到：' + $_.Exception.Message.Split([char]10)[0] + '（unknown，不当作 0 个）')
    exit 2
}
# 端点存在但换了形状（没有 unknowns_open 字段）= unknown，不是「0 条」
if (-not ($st.PSObject.Properties.Name -contains 'unknowns_open')) {
    Write-Output 'opsagent/status 没有 unknowns_open 字段（unknown，不当作 0 个）'
    exit 2
}

$items = @($st.unknowns_open)
$now = Get-Date
Write-Output ('=== 未消解 unknown ===  base=' + $Base + '  时间=' + $now.ToString('yyyy-MM-dd HH:mm:ss'))
Write-Output ('端点 enabled=' + $st.enabled + '  interval_sec=' + $st.interval_sec + '  healthy_frac=' + $st.healthy_frac)
Write-Output ''

$missing = 0
$i = 0
foreach ($u in $items) {
    $i++
    $id = [string]$u.id
    $q = [string]$u.question
    $req = [string]$u.requires
    $rev = $u.revision
    Write-Output ('[' + $i + '] ' + $id + '  revision=' + $(if ($null -ne $rev) { $rev } else { 'unknown' }))
    Write-Output ('    问题：' + $(if ($q) { $q } else { 'unknown' }))
    Write-Output ('    需要：' + $(if ($req) { $req } else { 'unknown' }))
    # 纪律检查：unknown 必须带 requires + revision；缺了就是台账本身不合格
    if (-not $req -or $null -eq $rev) { $missing++ }
}
if ($items.Count -eq 0) { Write-Output '（清单为空：当前 0 条未消解）' }
Write-Output ''
Write-Output ('合计 ' + $items.Count + ' 条未消解')
Write-Output ('[OK] ' + ($items.Count - $missing) + '/' + $items.Count + ' 条都带 requires + revision' + $(if ($missing) { '  ⚠️ 有 ' + $missing + ' 条不合格' } else { '' }))

# 与 /metrics 的 gauge 对账：两处暴露同一批 unknown，计数不一致就是可观测性漂移
$gauge = $null
try {
    $m = Get-Text ($Base + '/metrics') $apiKey
    foreach ($ln in ($m -split "`n")) {
        if ($ln -match '^yg_gateway_unknowns_open\s+(\d+)') { $gauge = [int]$Matches[1]; break }
    }
} catch { }
if ($null -eq $gauge) {
    Write-Output 'gauge 对账：/metrics 没读到 yg_gateway_unknowns_open（unknown，不是 0）'
} elseif ($gauge -ne $items.Count) {
    Write-Output ('[WARN] gauge 对账不一致：/metrics=' + $gauge + '  清单=' + $items.Count + '（两处暴露漂移，需查 OpenUnknownCount 与 AllOpenUnknowns 口径）')
} else {
    Write-Output ('[OK] /metrics yg_gateway_unknowns_open=' + $gauge + ' 与清单条数一致')
}

if ($items.Count -gt 0) {
    Write-Output ''
    Write-Output ('[WARN] ' + $items.Count + ' 条 open unknown 是**信号不是故障**；各自 requires 写明了需要什么观察才能消解')
    Write-Output '       推断不能消解推断（AGENTS.md：消解只能由合格的观察证据完成）。'
}

if ($FailOnOpen -and $items.Count -gt 0) { exit 1 }
exit 0
