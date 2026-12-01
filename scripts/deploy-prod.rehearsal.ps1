# deploy-prod.rehearsal.ps1 — deploy-prod.ps1 的排练（负向 + 正向），**不碰生产**
#
# 为什么需要：换版脚本本身的正确性无法靠读代码确认——它做的恰恰是「让服务短暂不可用」
# 这件事。一旦脚本自己的回滚路径有 bug，坏处比没有脚本更大（会自信地把生产搞停）。
# 本排练在一个 %TEMP% 沙箱里跑完整流程：沙箱有自己的 config.json / auths(空) / data/，
# 端口用 7864，**绝不读写 D:\yg-gateway 的 auths 或 data**（R1：凭证不出 auths/）。
#
# 四个场景（都用同一个 deploy-prod.ps1 实现）：
#   A1 坏 exe（不是合法 PE，33 字节文本）→ **预检在停服前拒绝**：生产零触碰
#      （没备份、没替换、没停服、没下发启动命令 —— 四条硬证据逐项断言）
#   A2 坏 exe（合法 PE 但立刻退出，where.exe）→ 预检放行 → 健康轮询超时 →
#      **必须自动回滚**且服务恢复、回滚日志与失败现场分开
#   B  好 exe（另一个真的能跑的旧构建）→ 替换生效、备份是旧 exe、健康检查通过；
#      同时兼作**防拖死**回归断言（见该段注释：常驻孙子进程不得拖住调用方管道）
#   C  -DryRun 不得改动任何东西
#
# 为什么 A1 与 A2 是两条不同的路：坏 exe 有两种坏法，坏在不同层次。
#   - 「根本不是 PE」在**停服之前**就能判出来（读 MZ/PE 签名），所以 A1 的验收标准是
#     「一步都没走」——这比「走了再回滚」严，也是它该有的语义；
#   - 「是 PE 但跑不起来」只能靠健康轮询判，所以 A2 的验收标准是「自动回滚且服务恢复」。
# 预检的存在还顺带挡掉一个真实危害：把非 PE 当 exe 启动会让 Windows 弹**模态对话框**
# （「不支持的 16 位应用程序」），launcher 卡在等人点确定上——err 日志 0 字节、文件被占住、
# 回滚覆盖式写入失败、桌面留一个要人点的窗口。这是本轮实测到的现场，见 LESSONS.md L-12。
#
# 沙箱一律传 -MinHealthy 0：沙箱没有账号，/healthz 返回 503 且 healthy=0（探针实测），
# 默认 MinHealthy=1 在生产上是对的、在沙箱里永远不成立——不传就会把「起来了但没账号」
# 误判成「没起来」，回滚断言全部失真（本排练第一版就是这么错的）。
#
# 用法：powershell -NoProfile -File scripts/deploy-prod.rehearsal.ps1
# 退出码：0 = 全过；1 = 有断言失败；2 = 排练自身失败（沙箱建不起来等）
#
# 边界（明说的局限，不是放水）：
#   - 冒烟三条（/v1/models + 非流式 + 流式）**不在**本排练覆盖内：沙箱没有账号，
#     打真实上游必然失败。那三条由生产实弹跑一次覆盖（见 change summary）。
#     本排练用 -SkipSmoke 换掉，其余环节（备份/端口轮询/替换/健康/回滚/不拖死）逐项断言。

param(
    [string]$ScriptPath = '',
    [string]$GoodExe = '',
    [string]$OtherExe = ''
)

# 沙箱启动等待上限（秒）。为什么不是固定 sleep：首跑曾因 CPU 忙而假失败 2 项
# （「沙箱服务已启动」），一次会偶发误报的安全网会训练人忽略红灯。
# 环境变量可用来自证超时/诊断路径（REHEARSAL_START_TIMEOUT_SEC=0）。
$SandboxStartTimeoutSec = 20
if ($env:REHEARSAL_START_TIMEOUT_SEC) { $SandboxStartTimeoutSec = [int]$env:REHEARSAL_START_TIMEOUT_SEC }

$ErrorActionPreference = 'Stop'
$repoRoot = Split-Path -Parent $PSScriptRoot

if (-not $ScriptPath) { $ScriptPath = Join-Path $PSScriptRoot 'deploy-prod.ps1' }
if (-not $GoodExe) { $GoodExe = 'D:\yg-gateway\yg-gateway.exe' }
if (-not $OtherExe) { $OtherExe = Join-Path $repoRoot 'yg-gateway.exe' }

$sandbox = Join-Path $env:TEMP 'yg-deploy-rehearsal'
# 报告写到沙箱**外面**：沙箱每个场景都会被重建，被清掉的报告等于没有证据（第一版踩过）
$reports = Join-Path $env:TEMP 'yg-deploy-rehearsal-reports'
$port = 7864
if (Test-Path -LiteralPath $reports) { Remove-Item -LiteralPath $reports -Recurse -Force }
New-Item -ItemType Directory -Force -Path $reports | Out-Null

$failures = New-Object System.Collections.ArrayList
$script:checkTotal = 0
function Check($cond, $msg) {
    $script:checkTotal++
    if ($cond) {
        Write-Host ('  [OK]   ' + $msg) -ForegroundColor Green
    } else {
        Write-Host ('  [FAIL] ' + $msg) -ForegroundColor Red
        [void]$failures.Add($msg)
    }
}
function Section($t) { Write-Host ''; Write-Host ('--- ' + $t) -ForegroundColor Cyan }
function Sha256($p) { if (Test-Path -LiteralPath $p) { (Get-FileHash -LiteralPath $p -Algorithm SHA256).Hash } else { '' } }

function Get-SandboxListenerPid($p) {
    $lines = @(netstat -ano | Where-Object { $_ -match (':' + $p + '\s') -and $_ -match 'LISTENING' })
    if ($lines.Count -eq 0) { return $null }
    $cols = @($lines[0].Trim() -split '\s+')
    return $cols[$cols.Length - 1]
}

function Stop-Sandbox() {
    $pidOnPort = Get-SandboxListenerPid $port
    if ($pidOnPort) { taskkill /PID $pidOnPort /F 2>&1 | Out-Null }
    # cmd.exe 是网关的父进程，会一直等到网关退出；万一网关已被杀它还赖着，就一起收掉
    $leftover = @(Get-CimInstance Win32_Process -ErrorAction SilentlyContinue | Where-Object {
            $_.Name -eq 'cmd.exe' -and $_.CommandLine -and $_.CommandLine -like ('*' + $sandbox + '*') })
    foreach ($m in $leftover) { taskkill /PID $m.ProcessId /F 2>&1 | Out-Null }
    Start-Sleep -Milliseconds 700
}

# 沙箱目录的清理必须**容忍锁**：失败时最多杀一次本沙箱的残留进程再重试，仍失败就明确报错，
# 而不是让 Remove-Item 的异常把整场排练带走（第一版就是这样：A1 的残留日志被锁 →
# A2 的建沙箱抛异常 → 后面所有场景一个都没跑）。
function Clear-SandboxDir() {
    if (-not (Test-Path -LiteralPath $sandbox)) { return $true }
    for ($attempt = 1; $attempt -le 2; $attempt++) {
        try {
            Remove-Item -LiteralPath $sandbox -Recurse -Force -ErrorAction Stop
            return $true
        } catch {
            if ($attempt -eq 1) { Stop-Sandbox }
        }
    }
    return (-not (Test-Path -LiteralPath $sandbox))
}

# 起沙箱服务：**与生产同形态**（借 cmd 做重定向）。若这里图省事用
# Start-Process -RedirectStandardError，这个常驻孙子进程会拖住调用方（本文件所在 PowerShell）
# 的 stdout 管道——排练自己就会挂死，而那不是生产的错。
function Test-PortOpen([int]$port) {
    $client = New-Object System.Net.Sockets.TcpClient
    try {
        $iar = $client.BeginConnect('127.0.0.1', $port, $null, $null)
        if ($iar.AsyncWaitHandle.WaitOne(300)) { $client.EndConnect($iar); return $true }
        return $false
    } catch { return $false } finally { $client.Close() }
}

# 有界轮询到端口监听为止（不是固定 sleep）：起进程 2 秒在空闲机上够、在并发跑门禁时不够。
# 超时不静默——把子进程的 err/out 日志尾巴打出来，让失败自带现场（否则只能重跑去猜）。
function Wait-PortListen([int]$port, [int]$timeoutSec) {
    $deadline = (Get-Date).AddSeconds($timeoutSec)
    while ((Get-Date) -lt $deadline) {
        if (Test-PortOpen $port) { return $true }
        Start-Sleep -Milliseconds 200
    }
    return $false
}

function Start-SandboxInstance([string]$tag) {
    $exePath = Join-Path $sandbox 'yg-gateway.exe'
    $outLog = Join-Path $sandbox ($tag + '.out.log')
    $errLog = Join-Path $sandbox ($tag + '.err.log')
    $inner = '"' + $exePath + '" -config "' + (Join-Path $sandbox 'config.json') + '" > "' + $outLog + '" 2> "' + $errLog + '"'
    # 整串再包一层引号：cmd /c 会剥掉「以引号开头的整串」的最外一对引号，剥掉后重定向被吃掉、
    # 进程静默不启动（实测 listeners=0 且日志 0 字节）。见 deploy-prod.ps1 Start-Instance 注释。
    $null = Start-Process -FilePath $env:ComSpec -ArgumentList @('/c', ('"' + $inner + '"')) `
        -WorkingDirectory $sandbox -WindowStyle Hidden
    if (-not (Wait-PortListen 7864 $SandboxStartTimeoutSec)) {
        Write-Host ('  [WARN] 沙箱服务在 ' + $SandboxStartTimeoutSec + 's 内未监听 7864，打子进程日志尾巴：') -ForegroundColor Yellow
        if (@(@($errLog, $outLog) | Where-Object { Test-Path -LiteralPath $_ }).Count -eq 0) {
            Write-Host '         | （两个日志文件都还没生成：进程可能根本没起来，或被策略拦住）' -ForegroundColor DarkGray
        }
        foreach ($lf in @($errLog, $outLog)) {
            if (-not (Test-Path -LiteralPath $lf)) { continue }
            Write-Host ('         | ' + (Split-Path -Leaf $lf) + '（' + (Get-Item -LiteralPath $lf).Length + ' 字节）:') -ForegroundColor DarkGray
            foreach ($ln in @(Get-Content -LiteralPath $lf -Encoding UTF8 -Tail 8)) { Write-Host ('         | ' + $ln) -ForegroundColor DarkGray }
        }
    }
}

# 用 PowerShell 5.1 起子脚本，捕获退出码与全部输出
function Invoke-Deploy([string[]]$DeployArgs) {
    $call = @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $ScriptPath) + $DeployArgs
    $out = & powershell @call 2>&1
    return [pscustomobject]@{ ExitCode = $LASTEXITCODE; Output = ($out | Out-String) }
}

# 断言失败时把子脚本的完整输出打出来——不然「退出码不符」这句话里没有可诊断的信息，
# 只能重跑一次去猜（本排练第一版就是这么丢掉两条失败证据的）。
function Show-DeployOutput($r, [string]$why) {
    Write-Host ('  [INFO] ' + $why + '，子脚本输出：') -ForegroundColor DarkGray
    foreach ($ln in @(($r.Output -split "`r?`n") | Select-Object -Last 25)) {
        Write-Host ('         | ' + $ln) -ForegroundColor DarkGray
    }
}

function New-Sandbox([string]$exe) {
    if (-not (Clear-SandboxDir)) {
        Write-Host ('  [FAIL] 沙箱目录清不干净（有进程占用）：' + $sandbox) -ForegroundColor Red
        [void]$failures.Add('沙箱目录清不干净')
        return $false
    }
    foreach ($d in @($sandbox, (Join-Path $sandbox 'auths'), (Join-Path $sandbox 'data'))) {
        New-Item -ItemType Directory -Force -Path $d | Out-Null
    }
    $cfg = @'
{
  "listen": "127.0.0.1:7864",
  "api_key": "rehearsal-key",
  "auth_dir": "./auths",
  "state_file": "./data/state.json",
  "logging": { "request_archive_enabled": false },
  "schedule": {
    "checkin_enabled": false, "growth_enabled": false, "travel_enabled": false,
    "activity_enabled": false, "keepalive_enabled": false, "blackcat_enabled": false,
    "balance_refresh_enabled": false
  }
}
'@
    [System.IO.File]::WriteAllText((Join-Path $sandbox 'config.json'), $cfg)
    Copy-Item -LiteralPath $exe -Destination (Join-Path $sandbox 'yg-gateway.exe')
    return $true
}

# --------------------------------------------------------------------------
Section '前置检查'
# --------------------------------------------------------------------------
if (-not (Test-Path -LiteralPath $ScriptPath)) {
    Write-Host ('  [FAIL] 找不到部署脚本：' + $ScriptPath) -ForegroundColor Red
    exit 2
}
Check $true ('部署脚本存在：' + $ScriptPath)
if (-not (Test-Path -LiteralPath $GoodExe)) {
    Write-Host ('  [FAIL] 找不到已知可用的 exe：' + $GoodExe) -ForegroundColor Red
    exit 2
}
$goodHash = Sha256 $GoodExe
Check $true ('已知可用 exe：' + $GoodExe + '  sha256=' + $goodHash.Substring(0, 16))

$otherHash = ''
if (Test-Path -LiteralPath $OtherExe) {
    $otherHash = Sha256 $OtherExe
    if ($otherHash -eq $goodHash) {
        # 两个路径指向**同一个构建**（例如刚重新构建过仓库根的 exe）——这不是失败，
        # 只是「第二个可跑 exe」这个夹具不存在了：场景 B 仍然验机制（备份/替换/健康/
        # 不拖死），但不验「哈希确实变了」。把这条当硬断言是错的：排练不该依赖
        # 「恰好有一个旧的、内容不同的二进制躺在某处」——那会让排练在正常重构后假红。
        Write-Host '  [WARN] 第二个 exe 与第一个是同一个构建（哈希相同）：场景 B 只验机制、不验哈希变化' -ForegroundColor Yellow
        $otherHash = ''
    } else {
        Check $true ('第二个可跑 exe 与第一个不同：' + $otherHash.Substring(0, 16))
    }
} else {
    Write-Host ('  [WARN] 没有第二个可跑 exe（' + $OtherExe + '）：场景 B 只验机制、不验哈希变化') -ForegroundColor Yellow
}

# 沙箱端口必须空闲
if (Get-SandboxListenerPid $port) {
    Write-Host ('  [FAIL] 沙箱端口 ' + $port + ' 已被占用，先清理再跑') -ForegroundColor Red
    exit 2
}
Check $true ('沙箱端口 ' + $port + ' 空闲')

# --------------------------------------------------------------------------
Section '场景 A1：坏 exe（不是合法 PE）→ 预检必须在停服前拒绝，生产零触碰'
# --------------------------------------------------------------------------
try {
    [void](New-Sandbox $GoodExe)
    $exePath = Join-Path $sandbox 'yg-gateway.exe'

    # 先手动把沙箱服务拉起来（模拟「生产上正跑着旧版」）
    Start-SandboxInstance 'pre-a1'
    $pidBefore = Get-SandboxListenerPid $port
    Check ([bool]$pidBefore) '沙箱服务已启动（前置状态：旧版在跑）'

    # 造一个「不是合法 PE」的坏 exe（33 字节文本，比 10MB 的网关小两个数量级）
    $badExe = Join-Path $sandbox 'bad.exe'
    [System.IO.File]::WriteAllText($badExe, 'this is not a portable executable')

    $report = Join-Path $reports 'report-a1.json'
    $r = Invoke-Deploy @('-Exe', $badExe, '-ProdDir', $sandbox, '-Port', "$port",
        '-Feature', 'rehearsal-a1', '-HealthTimeoutSec', '5', '-MinHealthy', '0', '-SkipSmoke',
        '-ReportPath', $report, '-LogDir', $sandbox)

    $exitOk = ($r.ExitCode -eq 1)
    Check $exitOk ('退出码 = 1（预检拒绝，未进入换版流程），实际 ' + $r.ExitCode)
    if (-not $exitOk) { Show-DeployOutput $r 'A1 退出码不符' }

    if (Test-Path -LiteralPath $report) {
        $j = Get-Content -LiteralPath $report -Raw -Encoding UTF8 | ConvertFrom-Json
        Check ($j.stage -eq 'rejected-not-pe') ('报告 stage = rejected-not-pe，实际 ' + $j.stage)
        Check ($j.rolled_back -eq $false) '报告 rolled_back = false（根本没换，谈不上回滚）'
        Check ($j.backup_path -eq '') '报告 backup_path 为空'
    } else {
        Check $false '产出了 JSON 报告'
    }

    # 「生产零触碰」的四条硬证据：没备份、没替换、没停服、没下发启动命令
    $baks = @(Get-ChildItem -LiteralPath $sandbox -Filter 'yg-gateway.exe.pre-*.bak' -ErrorAction SilentlyContinue)
    Check ($baks.Count -eq 0) '没有产生备份（= 没进流程）'
    Check ((Sha256 $exePath) -eq $goodHash) '沙箱 exe 未被替换'
    $staged = @(Get-ChildItem -LiteralPath $sandbox -Filter '*.staged' -ErrorAction SilentlyContinue)
    Check ($staged.Count -eq 0) '没有 .staged 残留'
    $newLogs = @(Get-ChildItem -LiteralPath $sandbox -Filter 'yg-gateway-*.err.log' -ErrorAction SilentlyContinue)
    Check ($newLogs.Count -eq 0) '没有产生新实例的日志文件（= 没下发启动命令）'
    Start-Sleep -Milliseconds 500
    $pidAfter = Get-SandboxListenerPid $port
    Check ($pidAfter -eq $pidBefore) ('旧版仍在跑且是同一个进程（PID ' + $pidBefore + ' → ' + $pidAfter + '，= 没停服）')
} finally {
    Stop-Sandbox
}

# --------------------------------------------------------------------------
Section '场景 A2：坏 exe（合法 PE 但立刻退出）→ 健康轮询超时 → 必须自动回滚'
# --------------------------------------------------------------------------
try {
    [void](New-Sandbox $GoodExe)
    $exePath = Join-Path $sandbox 'yg-gateway.exe'

    $p = Start-SandboxInstance 'pre-a2'
    Check ([bool](Get-SandboxListenerPid $port)) '沙箱服务已启动（前置状态：旧版在跑）'

    # where.exe 是合法 PE，但没有 -config 参数、立刻退出 → 永远不监听
    $badExe2 = Join-Path $sandbox 'where.exe'
    Copy-Item 'C:\Windows\System32\where.exe' -Destination $badExe2

    $report = Join-Path $reports 'report-a2.json'
    $r = Invoke-Deploy @('-Exe', $badExe2, '-ProdDir', $sandbox, '-Port', "$port",
        '-Feature', 'rehearsal-a2', '-HealthTimeoutSec', '5', '-MinHealthy', '0', '-SkipSmoke',
        '-ReportPath', $report, '-LogDir', $sandbox)

    $exitOk2 = ($r.ExitCode -eq 2)
    Check $exitOk2 ('退出码 = 2（健康超时后回滚），实际 ' + $r.ExitCode)
    if (-not $exitOk2) { Show-DeployOutput $r 'A2 退出码不符' }
    if (Test-Path -LiteralPath $report) {
        $j = Get-Content -LiteralPath $report -Raw -Encoding UTF8 | ConvertFrom-Json
        Check ($j.rolled_back -eq $true) '报告 rolled_back = true'
        Check ($j.stage -eq 'rolled-back') ('报告 stage = rolled-back，实际 ' + $j.stage)
        Check ($j.backup_path -and (Test-Path -LiteralPath $j.backup_path)) '备份文件存在（说明确实替换过才回滚）'
        if ($j.backup_path -and (Test-Path -LiteralPath $j.backup_path)) {
            Check ((Sha256 $j.backup_path) -eq $goodHash) '备份内容 = 替换前的旧 exe（哈希一致）'
        }
        Check ($j.rollback_log_path -and $j.rollback_log_path -ne $j.log_path) '回滚用了独立的日志文件（不覆盖失败现场）'
        Check ((Sha256 $exePath) -eq $goodHash) '沙箱 exe 已恢复成旧版'
    } else {
        Check $false '产出了 JSON 报告'
    }
    Start-Sleep -Seconds 1
    Check ([bool](Get-SandboxListenerPid $port)) '回滚后服务重新在跑'
} finally {
    Stop-Sandbox
}

# --------------------------------------------------------------------------
Section '场景 B：好 exe → 替换生效 + 备份是旧版'
# --------------------------------------------------------------------------
try {
    [void](New-Sandbox $GoodExe)
    $exePath = Join-Path $sandbox 'yg-gateway.exe'

    $p = Start-SandboxInstance 'pre-b'
    Check ([bool](Get-SandboxListenerPid $port)) '沙箱服务已启动（前置状态：旧版在跑）'

    $newExe = if ($otherHash) { $OtherExe } else { $GoodExe }
    $report = Join-Path $reports 'report-b.json'
    # -MinHealthy 0：沙箱 0 账号，/healthz 返回 503 且 healthy=0 —— 这里验的是「进程活着并能出 JSON」
    $bSw = [System.Diagnostics.Stopwatch]::StartNew()
    $r = Invoke-Deploy @('-Exe', $newExe, '-ProdDir', $sandbox, '-Port', "$port",
        '-Feature', 'rehearsal-b', '-HealthTimeoutSec', '15', '-MinHealthy', '0', '-SkipSmoke',
        '-ReportPath', $report, '-LogDir', $sandbox)
    $bSw.Stop()

    # 场景 B 兼作「防拖死」回归断言：部署成功后新实例**继续常驻**，若 Start-Instance 用
    # Start-Process -RedirectStandard*，孙子进程会持有调用方 stdout 管道 → 这个 & 调用
    # 会一直阻塞到网关退出。定时上界就是牙齿。
    Check ($bSw.ElapsedMilliseconds -lt 30000) ('部署调用及时返回，未被常驻子进程拖死（' + $bSw.ElapsedMilliseconds + 'ms < 30000ms）')

    $exitOkB = ($r.ExitCode -eq 0)
    Check $exitOkB ('退出码 = 0（部署成功），实际 ' + $r.ExitCode + '（-SkipSmoke 时不因冒烟失败）')
    if (-not $exitOkB) { Show-DeployOutput $r 'B 退出码不符' }
    if (Test-Path -LiteralPath $report) {
        $j = Get-Content -LiteralPath $report -Raw -Encoding UTF8 | ConvertFrom-Json
        Check ($j.health_ok -eq $true) '报告 health_ok = true'
        Check ($j.rolled_back -eq $false) '报告 rolled_back = false'
        Check ($j.skipped_smoke -eq $true) '报告 skipped_smoke = true'
        Check ($j.backup_path -and (Test-Path -LiteralPath $j.backup_path)) '备份文件存在'
        if ($j.backup_path -and (Test-Path -LiteralPath $j.backup_path)) {
            Check ((Sha256 $j.backup_path) -eq $goodHash) '备份 = 替换前的旧 exe（旧版哈希）'
        }
        Check ($j.exe_hash_after -eq (Sha256 $exePath)) '报告里的新哈希 = 磁盘上的新 exe'
    } else {
        Check $false '产出了 JSON 报告'
    }
    Check ((Sha256 $exePath) -eq (Sha256 $newExe)) '沙箱 exe = 传入的新 exe（替换真的发生了）'
    if ($otherHash) { Check ((Sha256 $exePath) -ne $goodHash) '新 exe 与旧 exe 哈希不同（替换可见）' }
    if (Test-Path -LiteralPath $report) {
        $jb = Get-Content -LiteralPath $report -Raw -Encoding UTF8 | ConvertFrom-Json
        $headNow = @(git -C $repoRoot rev-parse --short HEAD 2>$null)
        $dirtyNow = @(git -C $repoRoot status --porcelain 2>$null | Where-Object { $_ })
        Check ($jb.git_head -eq [string]$headNow[0]) ('报告记了源码 HEAD（= ' + $headNow[0] + '，产物可追溯）')
        Check ($jb.git_dirty_files -eq $dirtyNow.Count) ('报告记了脏文件数（= ' + $dirtyNow.Count + '）')
    }
    Start-Sleep -Seconds 1
    Check ([bool](Get-SandboxListenerPid $port)) '新版本在跑（端口有监听）'
} finally {
    Stop-Sandbox
}

# --------------------------------------------------------------------------
Section '场景 E：-Build + 脏工作区 → 必须在构建之前拒绝'
# --------------------------------------------------------------------------
# 为什么有这条：生产实弹之后才发现脚本答不出「生产在跑的是哪份源码」——当时部署的 exe
# 既不等于当时 HEAD（12fa651）的**干净构建**（4AC4F50B），也不等于事后工作区的构建（31CD36CB）：
# 它是**一个不对应任何提交的工作区快照**（工作区里有别的会话的在途改动）。
# 现在 -Build 遇到脏工作区在构建之前就拒绝（除非 -AllowDirty），并把 HEAD/脏文件数写进报告。
try {
    [void](New-Sandbox $GoodExe)
    $exePath = Join-Path $sandbox 'yg-gateway.exe'
    $beforeE = Sha256 $exePath
    $repoExe = Join-Path $repoRoot 'yg-gateway.exe'
    $repoExeBefore = Sha256 $repoExe
    $dirtyNow = @(git -C $repoRoot status --porcelain 2>$null | Where-Object { $_ })

    if ($dirtyNow.Count -gt 0) {
        $report = Join-Path $reports 'report-e.json'
        $r = Invoke-Deploy @('-Build', '-Exe', $repoExe, '-ProdDir', $sandbox, '-Port', "$port",
            '-Feature', 'rehearsal-e', '-SkipSmoke', '-ReportPath', $report, '-LogDir', $sandbox)
        $exitOkE = ($r.ExitCode -eq 1)
        Check $exitOkE ('工作区不干净（' + $dirtyNow.Count + ' 个文件）→ 退出码 1，实际 ' + $r.ExitCode)
        if (-not $exitOkE) { Show-DeployOutput $r 'E 退出码不符' }
        if (Test-Path -LiteralPath $report) {
            $e = Get-Content -LiteralPath $report -Raw -Encoding UTF8 | ConvertFrom-Json
            Check ($e.stage -eq 'rejected-dirty-tree') ('报告 stage = rejected-dirty-tree，实际 ' + $e.stage)
            Check ($e.git_dirty -eq $true) '报告 git_dirty = true'
            Check ($e.git_dirty_files -eq $dirtyNow.Count) ('报告 git_dirty_files = ' + $dirtyNow.Count)
        } else {
            Check $false '产出了 JSON 报告'
        }
        Check ((Sha256 $repoExe) -eq $repoExeBefore) '仓库根的 exe 未被重新构建（拒绝发生在构建之前）'
        Check ((Sha256 $exePath) -eq $beforeE) '沙箱 exe 未被触碰'
    } else {
        Write-Host '  [WARN] 当前工作区是干净的：-Build 的拒绝路径无法测（不为了测它去弄脏仓库），本场景跳过' -ForegroundColor Yellow
    }
} finally {
    Stop-Sandbox
}

# --------------------------------------------------------------------------
Section '场景 C：-DryRun 不得改动任何东西'
# --------------------------------------------------------------------------
try {
    [void](New-Sandbox $GoodExe)
    $exePath = Join-Path $sandbox 'yg-gateway.exe'
    $before = Sha256 $exePath
    $r = Invoke-Deploy @('-Exe', $OtherExe, '-ProdDir', $sandbox, '-Port', "$port",
        '-Feature', 'rehearsal-c', '-DryRun', '-LogDir', $sandbox,
        '-ReportPath', (Join-Path $reports 'report-c-dryrun.json'))
    Check ($r.ExitCode -eq 0) ('退出码 = 0，实际 ' + $r.ExitCode)
    Check ((Sha256 $exePath) -eq $before) 'DryRun 后 exe 未被替换'
    $baks = @(Get-ChildItem -LiteralPath $sandbox -Filter '*.bak' -ErrorAction SilentlyContinue)
    Check ($baks.Count -eq 0) 'DryRun 未产生备份'
    Check (-not (Get-SandboxListenerPid $port)) 'DryRun 未启动任何进程'
} finally {
    Stop-Sandbox
    [void](Clear-SandboxDir)
}

# --------------------------------------------------------------------------
Section '场景 D：停服后替换失败 → 必须把旧版重新拉起来（C1 回归）'
# --------------------------------------------------------------------------
# 为什么必须有这条：A1/A2/B/C 都进不到「已停服、但替换失败」这条路——A1 在停服前就被预检拦下，
# A2/B 都能替换成功。而那条路原来直接 exit 1 就走了，**没有任何分支重启旧版**：退出码表却写
# 「生产未被改动或已恢复原状」。那是 L-9 要消灭的「生产停住」换了个触发点。
# 本场景把「替换必然失败」造出来，断言「旧版仍在跑」。
try {
    [void](New-Sandbox $GoodExe)
    $exePath = Join-Path $sandbox 'yg-gateway.exe'

    Start-SandboxInstance 'pre-d'
    Check ([bool](Get-SandboxListenerPid $port)) '沙箱服务已启动（前置状态：旧版在跑）'

    # 让「替换」必然失败：以 FileShare.Read 独占（不给 FILE_SHARE_DELETE）打开目标 exe
    # → 改名替换被拒；但镜像仍可被读取，所以「把旧版重新拉起」这条路本身是可用的。
    # 不用 FileShare.None：那会连启动都被拒，场景就退化成「什么都起不来」，验不到修复点。
    $lock = [System.IO.File]::Open($exePath, 'Open', 'Read', 'Read')
    try {
        $r = Invoke-Deploy @('-Exe', $GoodExe, '-ProdDir', $sandbox, '-Port', "$port",
            '-Feature', 'rehearsal-d', '-HealthTimeoutSec', '6', '-MinHealthy', '0', '-SkipSmoke',
            '-ReportPath', (Join-Path $reports 'report-d.json'), '-LogDir', $sandbox)
    } finally {
        $lock.Close()
    }

    $exitOkD = ($r.ExitCode -eq 1)
    Check $exitOkD ('退出码 = 1（替换失败，但已把旧版重新拉起 = 符合「已恢复原状」的语义），实际 ' + $r.ExitCode)
    if (-not $exitOkD) { Show-DeployOutput $r 'D 退出码不符' }

    $repD = Join-Path $reports 'report-d.json'
    if (Test-Path -LiteralPath $repD) {
        $d = Get-Content -LiteralPath $repD -Raw -Encoding UTF8 | ConvertFrom-Json
        Check ($d.stage -ne 'replaced') ('报告 stage 不得写成 replaced（替换并没发生），实际 ' + $d.stage)
        Check ($d.rolled_back -eq $true) '报告 rolled_back = true（已把旧版恢复运行）'
        Check ($d.rollback_failed -eq $false) '报告 rollback_failed = false'
    } else {
        Check $false '产出了 JSON 报告'
    }

    Check ((Sha256 $exePath) -eq $goodHash) '沙箱 exe 内容未被改坏（替换失败就该原样）'
    Start-Sleep -Seconds 1
    Check ([bool](Get-SandboxListenerPid $port)) '**替换失败后旧版仍在跑**（这条就是 C1 的牙齿）'
    $hD = $null
    try { $hD = Invoke-WebRequest -Uri ('http://127.0.0.1:' + $port + '/healthz') -UseBasicParsing -TimeoutSec 5 } catch { $hD = $_.Exception.Response }
    Check ($null -ne $hD) '替换失败后 /healthz 有响应'
} finally {
    Stop-Sandbox
}

# --------------------------------------------------------------------------
Section '场景 F：目标 exe 被独占占着（不给 FILE_SHARE_DELETE）→ 改名替换必须等到释放后成功'
# --------------------------------------------------------------------------
# 为什么（2026-12-01 agent-p1 生产换版实测踩到）：第 3/6 步 `Move-Item -Force` 直接撞
# "Cannot create a file when that file already exists."。受控实验证明这句话的真实含义是
# 「目标被独占打开、没给 FILE_SHARE_DELETE」，不是「路径写错」；当场的结果是一次回滚。
# 修法：改名也等待重试（与 Copy-WithRetry 同理，判据不变）。
# 本场景造「占 3 秒后放开」：
#   不带重试 → 替换立刻失败（退出码 1）；带重试 → 等到释放，替换成功（退出码 0）。
# 这条断言就是 Move-WithRetry 的牙齿：删掉重试，本场景会红。
try {
    [void](New-Sandbox $GoodExe)
    $exePath = Join-Path $sandbox 'yg-gateway.exe'

    Start-SandboxInstance 'pre-f'
    Check ([bool](Get-SandboxListenerPid $port)) '沙箱服务已启动（前置状态：旧版在跑）'

    # 锁持有者必须是**另一个进程**（Start-Job 是子进程），否则部署脚本自己就拿着锁。
    # 用标记文件确认「锁已拿到」再开始部署：反过来会变成「部署先跑完、锁才拿到」的假绿。
    $marker = Join-Path $sandbox 'lock-held.marker'
    $lockJob = Start-Job -ScriptBlock {
        param($p, $ms, $mk)
        $fs = [System.IO.File]::Open($p, 'Open', 'Read', 'Read')
        try {
            Set-Content -LiteralPath $mk -Value 'held'
            Start-Sleep -Milliseconds $ms
        } finally { $fs.Close() }
    } -ArgumentList $exePath, 3000, $marker

    $waited = 0
    while (-not (Test-Path -LiteralPath $marker) -and $waited -lt 8000) {
        Start-Sleep -Milliseconds 100
        $waited += 100
    }
    Check (Test-Path -LiteralPath $marker) '锁持有者已独占目标 exe（前置状态成立）'

    $r = Invoke-Deploy @('-Exe', $GoodExe, '-ProdDir', $sandbox, '-Port', "$port",
        '-Feature', 'rehearsal-f', '-HealthTimeoutSec', '10', '-MinHealthy', '0', '-SkipSmoke',
        '-ReportPath', (Join-Path $reports 'report-f.json'), '-LogDir', $sandbox)
    [void](Wait-Job -Job $lockJob -Timeout 15)
    Remove-Job -Job $lockJob -Force -ErrorAction SilentlyContinue

    $exitOkF = ($r.ExitCode -eq 0)
    Check $exitOkF ('退出码 = 0（等到句柄释放后替换成功，不判替换失败），实际 ' + $r.ExitCode)
    if (-not $exitOkF) { Show-DeployOutput $r 'F 退出码不符' }

    $repF = Join-Path $reports 'report-f.json'
    if (Test-Path -LiteralPath $repF) {
        $f = Get-Content -LiteralPath $repF -Raw -Encoding UTF8 | ConvertFrom-Json
        Check ($f.stage -eq 'done') ('报告 stage = done（替换真的发生了），实际 ' + $f.stage)
        Check ($f.rolled_back -ne $true) '报告 rolled_back 不为 true（没走到回滚）'
    } else {
        Check $false '产出了 JSON 报告'
    }

    Start-Sleep -Seconds 1
    Check ([bool](Get-SandboxListenerPid $port)) '换版后新实例在跑（端口有监听）'
} finally {
    Stop-Sandbox
}

# --------------------------------------------------------------------------
Section '结果'
# --------------------------------------------------------------------------
if ($failures.Count -gt 0) {
    Write-Host ('排练未通过：执行了 ' + $script:checkTotal + ' 项断言，其中 ' + $failures.Count + ' 项失败：') -ForegroundColor Red
    foreach ($f in $failures) { Write-Host ('   - ' + $f) -ForegroundColor Yellow }
    exit 1
}
Write-Host ('排练全部通过（执行断言 ' + $script:checkTotal + ' 项，0 失败）：') -ForegroundColor Green
Write-Host '  A1 非 PE 被预检拒绝且生产零触碰、A2 坏 PE 自动回滚、B 替换生效且不拖死调用方、C DryRun 无副作用、D 停服后替换失败也把旧版拉回来、E -Build 遇到脏工作区在构建前拒绝、F 目标被独占时改名重试等到释放后成功。' -ForegroundColor Green
Write-Host ('报告留档：' + $reports) -ForegroundColor Gray
exit 0
