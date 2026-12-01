# check-free-lanes.ps1 免费额度通道体检（F2/F3/F4 的验收工具，替代手敲 curl）。
#
# 为什么单独一支脚本：几家「白嫖」通道的验收只有三件事——base_url 通、key 认、
# 免费模型名还在。手敲 curl 容易把 key 打进 shell history，也容易忘了模型名已经下线。
#
# 用法：
#   powershell -NoProfile -File scripts/check-free-lanes.ps1                     # 读 D:\yg-gateway\config.json
#   powershell -NoProfile -File scripts/check-free-lanes.ps1 -Config .\config.json
#   powershell -NoProfile -File scripts/check-free-lanes.ps1 -Config .\config.json -Chat
#   powershell -NoProfile -File scripts/check-free-lanes.ps1 -Probe              # 无 key 也能跑：验 base_url 活着
#
# 纪律：**不打印 api_key**（R1），只打印前 4 位；不写任何文件；
# 没有 key 的通道报 skipped（unknown），不报 fail —— 没配/没 key ≠ 坏了。
#
# 状态码口径（四态）：
#   200        = 通了（观察到）
#   401 / 403  = 端点活着、只缺凭证（-Probe 下算「可达」，有 key 时算失败）
#   404 / 其它 = 端点可能变了（推断，需人看）
#   连不上     = unknown（不是「不可用」）
#
# -Probe 不读 config、不要 key：它回答的是「preset 里的 base_url 还对不对」。
# 表里的 base_url 是 internal/provider/provider.go 的静态副本；脚本会顺带比对 provider.go，
# 不一致就打 WARN（**以 Go 侧为准**）——不让手抄表悄悄漂移。

param(
    [string]$Config = "D:\yg-gateway\config.json",
    [switch]$Chat,
    [switch]$Probe
)

$ErrorActionPreference = "Stop"

# -SkipHttpErrorCheck 是 PowerShell **7** 的参数。本机只有 Windows PowerShell 5.1（实测
# 5.1.26100）：带 key 真跑到 4xx/5xx 时，旧写法会抛「找不到参数 SkipHttpErrorCheck」而不是
# 报状态码 —— 正好把 U3 的验收卡在「拿到 key 那天」。这里用 try/catch 取 Response，5.1/7 一致。
# UTF-8 两侧都要显式处理（2026-12-01 实测踩过）：① 传字符串 -Body 时 PS 5.1 按 ANSI 编码，
# 中文与 `×` 会变 `?`；② 响应缺 charset 时 `$r.Content` 按 Latin1 解码，`×` 变 `Ã—`、
# 中文整段乱码 —— 而本脚本要解析的正是含 `×` 的模型 id。`# ps-utf8-ok` 不适用本文件。
function Get-Http([string]$uri, [hashtable]$headers, [int]$timeoutSec = 15, [string]$method = 'GET', [string]$body = '') {
    $p = @{ Uri = $uri; Headers = $headers; UseBasicParsing = $true; TimeoutSec = $timeoutSec; Method = $method }
    if ($body) {
        $p.Body = [Text.Encoding]::UTF8.GetBytes($body)
        $p.ContentType = 'application/json; charset=utf-8'
    }
    try {
        $r = Invoke-WebRequest @p
        $txt = ''
        try { $txt = [Text.Encoding]::UTF8.GetString($r.RawContentStream.ToArray()) }
        catch { $txt = [string]$r.Content }
        return [pscustomobject]@{ StatusCode = [int]$r.StatusCode; Content = $txt }
    } catch {
        $resp = $_.Exception.Response
        if (-not $resp) { throw }
        $text = ''
        try {
            $sr = New-Object System.IO.StreamReader($resp.GetResponseStream(), [Text.Encoding]::UTF8)
            $text = $sr.ReadToEnd()
            $sr.Close()
        } catch { }
        return [pscustomobject]@{ StatusCode = [int]$resp.StatusCode; Content = $text }
    }
}

# preset 的 base_url / 免费模型（internal/provider/provider.go 的静态副本，仅供本脚本回落与 -Probe）
$PresetBase = [ordered]@{
    'qiniu'    = 'https://api.qnaigc.com/v1'
    'xfyun'    = 'https://maas-api.cn-huabei-1.xf-yun.com/v2'
    'zhipu'    = 'https://open.bigmodel.cn/api/paas/v4'
    'tokenhub' = 'https://tokenhub.tencentmaas.com/v1'
    'bailian'  = 'https://dashscope.aliyuncs.com/compatible-mode/v1'
}

function Show-PresetDrift {
    $go = Join-Path (Join-Path $PSScriptRoot '..') 'internal\provider\provider.go'
    if (-not (Test-Path -LiteralPath $go)) { return }
    $src = Get-Content -LiteralPath $go -Raw -Encoding UTF8
    foreach ($k in $PresetBase.Keys) {
        $m = [regex]::Match($src, '["'']' + $k + '["'']\s*:\s*\{(?<body>[\s\S]*?)\n\t\},')
        if (-not $m.Success) { Write-Output ("[WARN] provider.go 里没找到 preset " + $k + "（表可能过期）"); continue }
        $u = [regex]::Match($m.Groups['body'].Value, 'BaseURL:\s*"([^"]+)"')
        if ($u.Success -and $u.Groups[1].Value -ne $PresetBase[$k]) {
            Write-Output ("[WARN] preset " + $k + " 的 base_url 与 provider.go 不一致：表=" + $PresetBase[$k] + " Go=" + $u.Groups[1].Value + "（以 Go 为准）")
        }
    }
}

Show-PresetDrift

if ($Probe) {
    # 无 key 连通性探测：只看 base_url 是否还在那儿。免费模型名单是否还在，需要 key 才能看。
    $alive = 0; $dead = 0; $unknown = 0
    foreach ($k in $PresetBase.Keys) {
        $url = $PresetBase[$k] + '/models'
        try {
            $r = Get-Http $url @{} 15
            if ($r.StatusCode -eq 200) {
                $ids = @()
                try { $ids = @(($r.Content | ConvertFrom-Json).data | ForEach-Object { $_.id }) } catch { }
                Write-Output ("[" + $k + "] HTTP 200 无需 key 即可列目录，共 " + $ids.Count + " 个模型")
                $alive++
            } elseif ($r.StatusCode -eq 401 -or $r.StatusCode -eq 403) {
                Write-Output ("[" + $k + "] HTTP " + $r.StatusCode + " 端点活着、只缺凭证（UNKNOWN: key 未提供）")
                $alive++
            } else {
                Write-Output ("[" + $k + "] HTTP " + $r.StatusCode + " 端点形态可能变了（需人看）")
                $dead++
            }
        } catch {
            Write-Output ("[" + $k + "] 连不上：" + $_.Exception.Message.Split([char]10)[0] + "（unknown，不是「不可用」）")
            $unknown++
        }
    }
    Write-Output ""
    Write-Output ("连通性小结：可达 " + $alive + " / 形态存疑 " + $dead + " / 连不上(unknown) " + $unknown + "；凭证未验 = UNKNOWN")
    if ($dead -gt 0) { exit 1 }
    if ($unknown -gt 0) { exit 2 }
    exit 0
}

if (-not (Test-Path -LiteralPath $Config)) {
    Write-Output "config 不存在：$Config（跳过，不算失败）"
    exit 2
}

$raw = Get-Content -LiteralPath $Config -Raw -Encoding UTF8 | ConvertFrom-Json
$lanes = @($raw.providers | Where-Object { $_.preset -in @('qiniu', 'xfyun', 'zhipu', 'tokenhub', 'bailian') })
if ($lanes.Count -eq 0) {
    Write-Output "config 里没有 qiniu / xfyun / zhipu / tokenhub / bailian 通道（preset 字段）。"
    Write-Output "加一条即可，例如：{`"preset`":`"zhipu`",`"api_key`":`"<你的key>`",`"enabled`":true}"
    Write-Output "（base_url 可以不写：preset 会回落上表/Go 侧的值）"
    exit 2
}

$bad = 0
foreach ($p in $lanes) {
    $id = if ($p.id) { $p.id } else { $p.preset }
    $key = $p.api_key
    # base_url 回落：显式 > preset 表（config 里写 preset 即可，不必重复抄 URL）
    $base = if ($p.base_url) { $p.base_url } elseif ($PresetBase.Contains($p.preset)) { $PresetBase[$p.preset] } else { '' }
    if (-not $key) {
        Write-Output "[$id] skipped：没有 api_key（UNKNOWN，不是坏）　base_url=" + $(if ($base) { $base } else { '(未知)' })
        continue
    }
    if (-not $base) {
        Write-Output "[$id] skipped：没有 base_url（preset 未登记，需显式写 base_url）"
        continue
    }
    $mask = if ($key.Length -gt 4) { $key.Substring(0, 4) + '***' } else { '***' }
    $h = @{ Authorization = "Bearer $key" }

    $m = $null
    try { $m = Get-Http "$base/models" $h 15 } catch {
        Write-Output "[$id] key=$mask models=ERR $($_.Exception.Message.Split([char]10)[0])（unknown）"
        $bad++
        continue
    }
    if ($m.StatusCode -eq 200) {
        $ids = @()
        try { $ids = @(($m.Content | ConvertFrom-Json).data | ForEach-Object { $_.id }) } catch { }
        $hit = @($ids | Where-Object { $_ -match 'free|flash' })
        Write-Output "[$id] key=$mask models=200 共 $($ids.Count) 个；免费/flash 候选：$($hit -join ', ')"
    } else {
        Write-Output "[$id] key=$mask models=$($m.StatusCode)（key 无效 / 未实名 / 模型目录变了）" + $(if ($m.Content) { ' 体:' + ($m.Content -replace '\s+', ' ').Substring(0, [Math]::Min(160, $m.Content.Length)) } else { '' })
        $bad++
        continue
    }

    if ($Chat) {
        $model = if ($p.models) { [string]@($p.models)[0] } else { '' }
        if (-not $model) {
            Write-Output "[$id] chat skipped：config 未写 models，且 preset 免费模型名需带 key 才能确认（UNKNOWN）"
            continue
        }
        $body = @{ model = $model; messages = @(@{ role = 'user'; content = 'ping' }); max_tokens = 8 } | ConvertTo-Json -Depth 5
        try {
            $c = Get-Http "$base/chat/completions" $h 40 'POST' $body
            Write-Output "[$id] chat=$($c.StatusCode) model=$model"
            if ($c.StatusCode -ne 200) {
                if ($c.Content) { Write-Output ("      错误体：" + ($c.Content -replace '\s+', ' ')) }
                $bad++
            }
        } catch {
            Write-Output "[$id] chat=ERR $($_.Exception.Message.Split([char]10)[0])（unknown）"
            $bad++
        }
    }
}

if ($bad -gt 0) { exit 1 }
exit 0
