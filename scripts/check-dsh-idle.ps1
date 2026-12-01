# check-dsh-idle.ps1 — 「DSH 现在是否空闲」的机器判据（换版 7863 前用它，别靠感觉）。
#
# 为什么需要：7863 换版会中断在途请求。DSH 那条会话随时可能发请求，
# 「我这边看没人用」和「确实没有在途请求」是两件事。本脚本只认生产请求日志：
# 最近 N 秒内有没有 DSH（deepseek-harness）的请求。
#
# 用法：
#   powershell -NoProfile -File scripts/check-dsh-idle.ps1              # 默认 60s 窗口
#   powershell -NoProfile -File scripts/check-dsh-idle.ps1 -Seconds 120
#
# 退出码：0 = 空闲（可以换版）  1 = 不空闲（等）  2 = 判不了（日志读不到 → unknown，不当空闲）
#
# 口径说明：判据是「日志里最近一条 DSH 请求距今 ≥ N 秒」。它证明「刚刚没有流量」，
# 不证明「接下来 N 秒不会有」——换版动作要趁这个窗口立刻做完，别在窗口里先跑一轮回归。

param(
    [int]$Seconds = 60,
    [string]$LogDir = 'D:\yg-gateway\data\request-logs',
    [string]$UserAgentMatch = 'deepseek-harness'
)

$ErrorActionPreference = 'Stop'

$file = Join-Path $LogDir ('requests-' + (Get-Date -Format 'yyyy-MM-dd') + '.jsonl')
if (-not (Test-Path -LiteralPath $file)) {
    Write-Output ('日志不存在：' + $file + '（unknown，不当作空闲）')
    exit 2
}

# 只读尾部：换版判据不值得全量解析（一天几千行也快，但没必要）
$tail = Get-Content -LiteralPath $file -Tail 500
$lastDsh = $null
$lastDshModel = ''
foreach ($ln in $tail) {
    try { $o = $ln | ConvertFrom-Json } catch { continue }
    if (-not $o.user_agent) { continue }
    if ($o.user_agent -notmatch [regex]::Escape($UserAgentMatch)) { continue }
    $t = [datetime]$o.time
    if (($null -eq $lastDsh) -or ($t -gt $lastDsh)) { $lastDsh = $t; $lastDshModel = [string]$o.model }
}

if ($null -eq $lastDsh) {
    Write-Output ('最近 500 条里没有 DSH 请求 → 空闲（可换版）')
    exit 0
}

$idle = ([datetime]::Now - $lastDsh).TotalSeconds
$idleStr = [string]::Format('{0:N0}', $idle)
if ($idle -ge $Seconds) {
    Write-Output ('DSH 空闲 ' + $idleStr + 's（窗口要求 ' + $Seconds + 's；最后一条 ' + $lastDsh.ToString('HH:mm:ss') + ' ' + $lastDshModel + '）→ 可以换版')
    exit 0
}

$wait = [int]([math]::Ceiling($Seconds - $idle))
Write-Output ('DSH 不空闲：最后一条请求在 ' + $lastDsh.ToString('HH:mm:ss') + '（' + $lastDshModel + '），距今 ' + $idleStr + 's；再等约 ' + $wait + 's 复检')
exit 1
