# check-channels.ps1 — 盘「本地渠道网关」是否在跑、跑的是什么模型（D1 的只读体检）。
#
# 为什么需要：十家渠道的正确形态是旁挂（各家自己的本地网关，崩了不拖垮养号主链路）。
# 旁挂第一步不是改 YG 配置，而是先确认「哪些端口真的活着、活着的那家暴露了哪些模型」——
# 没有这个清单，providers[] 只能靠猜，猜错的表现是请求 404 却看不出是端口还是模型名的问题。
#
# 用法：
#   powershell -NoProfile -File scripts/check-channels.ps1
#   powershell -NoProfile -File scripts/check-channels.ps1 -Ports 8326,18900,8080 -TimeoutSec 2
#   powershell -NoProfile -File scripts/check-channels.ps1 -FromYgConfig            # 读 D:\yg-gateway\config.json
#   powershell -NoProfile -File scripts/check-channels.ps1 -KeyEnv YG_CH_KEY -Ports 8326
#   powershell -NoProfile -File scripts/check-channels.ps1 -Json | Out-File channels.json -Encoding utf8
#
# 纪律：
#   * 不打印 key（R1）：-KeyEnv 只读环境变量，回显永远是 `***`；不接受 -Key 明文参数。
#   * 只发 GET /v1/models，不花一次生成、不消耗积分。
#   * 四态口径：200 = alive（观察）；401/403 = need-auth（端点活着，只缺凭证）；
#     404 = bad-path（前缀不对，推断）；TCP 拒绝 = down（观察）；超时 = unknown。
#     **down 不等于「这家没有免费额度」，只等于「此刻这个端口没起」。**
#
# 退出码：0 = 至少一个端点活着（alive/need-auth）  1 = 全部 down  2 = 判不了（参数/网络异常）

param(
    [int[]]$Ports = @(8326, 8325, 18900, 18899, 8080, 8000, 3000, 4141, 11434, 9000),
    [string]$Config = 'D:\yg-gateway\config.json',
    [switch]$FromYgConfig,
    [int]$TimeoutSec = 3,
    [string]$KeyEnv = '',
    [switch]$Json
)

$ErrorActionPreference = 'Stop'
$results = @()

# 从 YG 生产配置里抽已配端口：providers[].base_url + fallback.endpoints[].base_url
function Get-PortsFromYgConfig([string]$path) {
    if (-not (Test-Path -LiteralPath $path)) { throw "config 不存在: $path" }
    $j = Get-Content -LiteralPath $path -Raw -Encoding UTF8 | ConvertFrom-Json
    $urls = @()
    if ($j.providers) { foreach ($p in $j.providers) { if ($p.base_url) { $urls += $p.base_url } } }
    if ($j.fallback) {
        if ($j.fallback.base_url) { $urls += $j.fallback.base_url }
        if ($j.fallback.endpoints) { foreach ($e in $j.fallback.endpoints) { if ($e.base_url) { $urls += $e.base_url } } }
    }
    $out = @()
    foreach ($u in $urls) {
        try {
            $uri = [Uri]$u
            if ($uri.IsLoopback -and $uri.Port -gt 0) { $out += [int]$uri.Port }
        } catch { }
    }
    return ($out | Select-Object -Unique)
}

if ($FromYgConfig) {
    $Ports = Get-PortsFromYgConfig $Config
    if (-not $Ports -or $Ports.Count -eq 0) {
        Write-Output "[info] config 里没有任何指向本机的 provider/fallback（D1 还没接线）"
        exit 0
    }
}

$key = ''
if ($KeyEnv) {
    $key = [Environment]::GetEnvironmentVariable($KeyEnv)
    if (-not $key) { Write-Output "[warn] 环境变量 $KeyEnv 为空，按无凭证探测（只会得到 need-auth）" }
}

function Test-Tcp([string]$host_, [int]$port, [int]$timeoutSec) {
    $c = New-Object System.Net.Sockets.TcpClient
    try {
        $iar = $c.BeginConnect($host_, $port, $null, $null)
        if (-not $iar.AsyncWaitHandle.WaitOne($timeoutSec * 1000, $false)) { return 'timeout' }
        $c.EndConnect($iar)
        return 'open'
    } catch {
        return 'refused'
    } finally {
        $c.Close()
    }
}

$sw = [Diagnostics.Stopwatch]::StartNew()
foreach ($port in $Ports) {
    $sw.Restart()
    $tcp = Test-Tcp '127.0.0.1' $port $TimeoutSec
    if ($tcp -ne 'open') {
        $state = if ($tcp -eq 'timeout') { 'unknown' } else { 'down' }
        $results += [pscustomobject]@{ port = $port; state = $state; status = 0; models = 0; ms = $sw.ElapsedMilliseconds; sample = @(); hint = "TCP $tcp" }
        continue
    }

    $headers = @{}
    if ($key) { $headers['Authorization'] = "Bearer $key" }
    $state = 'unknown'; $status = 0; $models = @(); $hint = ''
    try {
        $p = @{ Uri = "http://127.0.0.1:$port/v1/models"; Headers = $headers; UseBasicParsing = $true; TimeoutSec = $TimeoutSec; Method = 'GET' }
        try {
            $r = Invoke-WebRequest @p
            $status = [int]$r.StatusCode
            $txt = [Text.Encoding]::UTF8.GetString($r.RawContentStream.ToArray())
        } catch {
            $resp = $_.Exception.Response
            if (-not $resp) { throw }
            $status = [int]$resp.StatusCode
            $sr = New-Object System.IO.StreamReader($resp.GetResponseStream(), [Text.Encoding]::UTF8)
            $txt = $sr.ReadToEnd(); $sr.Close()
        }
        if ($status -eq 200) {
            $state = 'alive'
            try {
                $o = $txt | ConvertFrom-Json
                if ($o.data) { $models = @($o.data | ForEach-Object { $_.id }) }
                elseif ($o.models) { $models = @($o.models | ForEach-Object { if ($_.id) { $_.id } else { $_.name } }) }
            } catch { $hint = 'body 不是 JSON' }
        } elseif ($status -eq 401 -or $status -eq 403) {
            $state = 'need-auth'; $hint = '端点活着，缺凭证'
        } elseif ($status -eq 404) {
            $state = 'bad-path'; $hint = '没有 /v1/models 这个前缀'
        } else {
            $hint = "HTTP $status"
        }
    } catch {
        $state = 'unknown'; $hint = $_.Exception.Message
    }

    $results += [pscustomobject]@{
        port = $port; state = $state; status = $status; models = $models.Count
        ms = $sw.ElapsedMilliseconds; sample = @($models | Select-Object -First 3); hint = $hint
    }
}

if ($Json) {
    $results | ConvertTo-Json -Depth 5
} else {
    Write-Output ("{0,-6} {1,-10} {2,-6} {3,-6} {4}" -f 'PORT', 'STATE', 'HTTP', 'MODELS', 'NOTE')
    foreach ($r in $results) {
        $note = $r.hint
        if ($r.sample.Count -gt 0) { $note = ($r.sample -join ', ') }
        Write-Output ("{0,-6} {1,-10} {2,-6} {3,-6} {4}" -f $r.port, $r.state, $r.status, $r.models, $note)
    }
    $alive = @($results | Where-Object { $_.state -eq 'alive' -or $_.state -eq 'need-auth' }).Count
    $counts = ($results | Group-Object state | ForEach-Object { "$($_.Name)=$($_.Count)" }) -join ' '
    Write-Output ''
    Write-Output ("alive/need-auth: {0} / {1}    [{2}]" -f $alive, $results.Count, $counts)
    Write-Output "unknown ≠ 没有免费额度，只等于这些端口此刻连不上（没起或被防火墙丢包，两者本机分不出）"
}

$ok = @($results | Where-Object { $_.state -eq 'alive' -or $_.state -eq 'need-auth' }).Count
if ($ok -gt 0) { exit 0 } else { exit 1 }
