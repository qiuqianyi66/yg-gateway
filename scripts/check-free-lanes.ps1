# check-free-lanes.ps1 免费额度通道体检（F2/F3/F4 的验收工具，替代手敲 curl）。
#
# 为什么单独一支脚本：三家「白嫖」通道的验收只有三件事——base_url 通、key 认、
# 免费模型名还在。手敲 curl 容易把 key 打进 shell history，也容易忘了模型名已经下线。
#
# 用法：
#   powershell -NoProfile -File scripts/check-free-lanes.ps1                     # 读 D:\yg-gateway\config.json
#   powershell -NoProfile -File scripts/check-free-lanes.ps1 -Config .\config.json
#   powershell -NoProfile -File scripts/check-free-lanes.ps1 -Config .\config.json -Chat
#
# 纪律：**不打印 api_key**（R1），只打印前 4 位；不写任何文件；
# 没有 key 的通道报 skipped（unknown），不报 fail —— 没配 ≠ 坏了。

param(
    [string]$Config = "D:\yg-gateway\config.json",
    [switch]$Chat
)

$ErrorActionPreference = "Stop"

if (-not (Test-Path -LiteralPath $Config)) {
    Write-Output "config 不存在：$Config（跳过，不算失败）"
    exit 2
}

$raw = Get-Content -LiteralPath $Config -Raw | ConvertFrom-Json
$lanes = @($raw.providers | Where-Object { $_.preset -in @("qiniu", "xfyun", "zhipu", "tokenhub", "bailian") })
if ($lanes.Count -eq 0) {
    Write-Output "config 里没有 qiniu / xfyun / zhipu 通道（preset 字段）。"
    Write-Output "加一条即可，例如：{`"preset`":`"zhipu`",`"api_key`":`"<你的key>`",`"enabled`":true}"
    exit 2
}

$bad = 0
foreach ($p in $lanes) {
    $id = if ($p.id) { $p.id } else { $p.preset }
    $key = $p.api_key
    $base = if ($p.base_url) { $p.base_url } else { "" }
    if (-not $key) {
        Write-Output "[$id] skipped：没有 api_key（unknown，不是坏）"
        continue
    }
    if (-not $base) {
        Write-Output "[$id] skipped：没有 base_url（用 preset 时不应发生）"
        continue
    }
    $mask = if ($key.Length -gt 4) { $key.Substring(0, 4) + "***" } else { "***" }
    $h = @{ Authorization = "Bearer $key" }

    try {
        $m = Invoke-WebRequest -Uri "$base/models" -Headers $h -TimeoutSec 15 -SkipHttpErrorCheck
        if ($m.StatusCode -eq 200) {
            $ids = @(($m.Content | ConvertFrom-Json).data | ForEach-Object { $_.id })
            $hit = @($ids | Where-Object { $_ -match "free|flash" })
            Write-Output "[$id] key=$mask models=200 共 $($ids.Count) 个；免费/flash 候选：$($hit -join ', ')"
        } else {
            Write-Output "[$id] key=$mask models=$($m.StatusCode)（key 无效或未实名？）"
            $bad++
        }
    } catch {
        Write-Output "[$id] key=$mask models=ERR $($_.Exception.Message.Split([char]10)[0])"
        $bad++
        continue
    }

    if ($Chat) {
        $body = @{
            model    = if ($p.models) { @($p.models)[0] } else { "" }
            messages = @(@{ role = "user"; content = "ping" })
            max_tokens = 8
        } | ConvertTo-Json -Depth 5
        try {
            $c = Invoke-WebRequest -Uri "$base/chat/completions" -Method Post -Headers $h `
                -ContentType "application/json" -Body $body -TimeoutSec 40 -SkipHttpErrorCheck
            Write-Output "[$id] chat=$($c.StatusCode) model=$($body | ConvertFrom-Json | ForEach-Object { $_.model })"
            if ($c.StatusCode -ne 200) { $bad++ }
        } catch {
            Write-Output "[$id] chat=ERR $($_.Exception.Message.Split([char]10)[0])"
            $bad++
        }
    }
}

if ($bad -gt 0) { exit 1 }
exit 0
