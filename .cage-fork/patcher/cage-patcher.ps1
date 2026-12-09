<#
Keeps this fork and the local Cage installation on the latest upstream release
with the fork's fixes. Runs from Task Scheduler (see install.ps1); safe to run
by hand at any time. Windows PowerShell 5.1.

1. Sync: merge upstream main into the fork's main and push it. The fork's own
   commits keep their SHAs, so .cage-fork/patches.txt stays valid.
2. Build: for the installed Cage version vX, apply patches.txt on top of the
   upstream tag vX, build resources\cage.exe and push the result as vX-patched.
3. Swap: keep the signed original and put the patched build in its place. The
   patched backend restores the original by itself once an in-app update has
   been downloaded (patched-backend.json), so the signed installer still
   accepts the installation; the next run then patches the new version.
   A running Cage is only switched right after it started (an update restarts
   it); otherwise the swap waits until Cage is closed.

Conflicts never install anything: the signed original stays and a Windows
notification explains what needs attention. Log: see $LogFile.
#>
param(
    [switch]$NoSync,      # skip the GitHub fork sync
    [switch]$NoRestart    # never stop a running Cage to switch the backend
)

$ErrorActionPreference = 'Stop'
$ForkUrl      = 'https://github.com/CyberShadowX/Claude-Cage.git'
$UpstreamUrl  = 'https://github.com/Lee-xeo/Claude-Cage.git'
$Root         = 'F:\AI\Tools\cage-patcher'
$Repo         = Join-Path $Root 'repo'
$Work         = Join-Path $Root 'work'
$Builds       = Join-Path $Root 'builds'
$Install      = 'D:\Install_Free\Cage'
$CageProfile  = Join-Path $env:USERPROFILE '.claude-cage'
$LogFile      = 'F:\AI\AIProjects\Claude Code\logs\cage-patcher.log'
$Backend      = Join-Path $Install 'resources\cage.exe'
$Trash        = Join-Path (Split-Path $Install -Parent) '.cage-patcher-trash'
$RecordFile   = Join-Path $CageProfile 'patched-backend.json'
$OfficialSigner = 'LI SHI HAO'

function Write-Log([string]$Message) {
    $line = '{0:yyyy-MM-dd HH:mm:ss} {1}' -f (Get-Date), $Message
    New-Item -ItemType Directory -Path (Split-Path $LogFile) -Force | Out-Null
    if ((Test-Path $LogFile) -and (Get-Item $LogFile).Length -gt 2MB) { Move-Item $LogFile "$LogFile.1" -Force }
    Add-Content -LiteralPath $LogFile -Value $line -Encoding UTF8
    Write-Host $line
}

function Show-Notice([string]$Title, [string]$Text) {
    Write-Log "NOTICE $Title - $Text"
    try {
        [void][Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime]
        $xml = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02)
        $nodes = $xml.GetElementsByTagName('text')
        [void]$nodes.Item(0).AppendChild($xml.CreateTextNode($Title))
        [void]$nodes.Item(1).AppendChild($xml.CreateTextNode($Text))
        $app = '{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe'
        [Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($app).Show([Windows.UI.Notifications.ToastNotification]::new($xml))
    } catch { Write-Log "toast failed: $($_.Exception.Message)" }
}

# Repeated runs report one condition once; a new build or state notifies again.
function Show-NoticeOnce([string]$Key, [string]$Title, [string]$Text) {
    $marker = Join-Path $Root ('notices\' + ($Key -replace '[^\w.-]', '_'))
    if (Test-Path $marker) { Write-Log "($Title - already notified)"; return }
    New-Item -ItemType Directory -Path (Split-Path $marker) -Force | Out-Null
    Set-Content -LiteralPath $marker -Value (Get-Date).ToString('o')
    Show-Notice $Title $Text
}

# Native commands write progress to stderr; only the exit code means failure.
function Invoke-Native([string]$File, [string[]]$Arguments, [switch]$AllowFailure) {
    $saved = $ErrorActionPreference; $ErrorActionPreference = 'Continue'
    try { $output = & $File @Arguments 2>&1 | ForEach-Object { "$_" } } finally { $ErrorActionPreference = $saved }
    $code = $LASTEXITCODE
    if ($code -ne 0 -and -not $AllowFailure) {
        throw ("{0} {1} failed ({2}): {3}" -f $File, ($Arguments -join ' '), $code, (($output | Select-Object -Last 15) -join "`n"))
    }
    return [pscustomobject]@{ Code = $code; Output = $output }
}
function Invoke-RepoGit([string[]]$Arguments, [switch]$AllowFailure) { Invoke-Native 'git.exe' (@('-C', $Repo) + $Arguments) -AllowFailure:$AllowFailure }
function Invoke-WorkGit([string[]]$Arguments, [switch]$AllowFailure) { Invoke-Native 'git.exe' (@('-C', $Work) + $Arguments) -AllowFailure:$AllowFailure }

function Get-Sha256([string]$Path) { (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant() }

function Test-OfficialSignature([string]$Path) {
    $signature = Get-AuthenticodeSignature -LiteralPath $Path
    return $signature.Status -eq 'Valid' -and $signature.SignerCertificate.Subject -like "*$OfficialSigner*"
}

function Write-Utf8NoBom([string]$Path, [string]$Text) {
    [IO.File]::WriteAllText($Path, $Text, [Text.UTF8Encoding]::new($false))
}

# A running image is mapped by the loader; opening it without sharing fails.
function Test-InUse([string]$Path) {
    try { ([IO.File]::Open($Path, 'Open', 'Read', 'None')).Dispose(); return $false } catch { return $true }
}

function Read-Record {
    if (-not (Test-Path $RecordFile)) { return $null }
    try { return (Get-Content -LiteralPath $RecordFile -Raw | ConvertFrom-Json) } catch { return $null }
}

function Get-FolderKey([string]$Folder) {
    $bytes = [Text.Encoding]::UTF8.GetBytes([IO.Path]::GetFullPath($Folder).TrimEnd('\').ToUpperInvariant())
    return [BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash($bytes)).Replace('-', '')
}

# The signed updater and NSIS hold these while they replace the installation.
function Test-InstallationBusy {
    if (Test-Path "$Install.cage-installation.json") { return $true }
    $key = Get-FolderKey $Install
    foreach ($name in @("Global\Cage.Installation-$key", "Global\Cage.Update-$key")) {
        $existing = $null
        if ([Threading.Mutex]::TryOpenExisting($name, [ref]$existing)) { $existing.Dispose(); return $true }
    }
    return $false
}

function Initialize-Repository {
    if (-not (Test-Path (Join-Path $Repo '.git'))) {
        Write-Log "cloning $ForkUrl"
        New-Item -ItemType Directory -Path $Root -Force | Out-Null
        Invoke-Native 'git.exe' @('clone', '--filter=blob:none', $ForkUrl, $Repo) | Out-Null
    }
    if ((Invoke-RepoGit @('remote')).Output -notcontains 'upstream') { Invoke-RepoGit @('remote', 'add', 'upstream', $UpstreamUrl) | Out-Null }
    Invoke-RepoGit @('fetch', '--prune', 'origin') | Out-Null
    Invoke-RepoGit @('fetch', '--prune', '--tags', '--force', 'upstream', '+refs/heads/main:refs/remotes/upstream/main') | Out-Null
    Invoke-RepoGit @('checkout', '-q', '-B', 'main', 'origin/main') | Out-Null
    Invoke-RepoGit @('reset', '-q', '--hard', 'origin/main') | Out-Null
}

function Sync-Fork {
    if ((Invoke-RepoGit @('merge-base', '--is-ancestor', 'upstream/main', 'HEAD') -AllowFailure).Code -eq 0) {
        Write-Log 'fork main already contains upstream main'
        return
    }
    $upstream = ((Invoke-RepoGit @('rev-parse', '--short', 'upstream/main')).Output | Select-Object -First 1)
    $merge = Invoke-RepoGit @('merge', '--no-edit', '-m', 'Merge upstream main into fork', 'upstream/main') -AllowFailure
    if ($merge.Code -ne 0) {
        Invoke-RepoGit @('merge', '--abort') -AllowFailure | Out-Null
        Show-NoticeOnce "sync-$upstream" 'Cage fork 同步冲突' '上游 main 与 fork 的修复冲突，fork 未更新；请处理冲突后再同步。'
        return
    }
    Invoke-RepoGit @('push', 'origin', 'main') | Out-Null
    Write-Log ('fork main synced to ' + ((Invoke-RepoGit @('rev-parse', '--short', 'HEAD')).Output | Select-Object -First 1))
}

function Get-Patches {
    $text = (Invoke-RepoGit @('show', 'HEAD:.cage-fork/patches.txt')).Output
    return @($text | ForEach-Object { ($_ -replace '#.*$', '').Trim() } | Where-Object { $_ } | ForEach-Object { ($_ -split '\s+')[0] })
}

# Returns the build folder, or $null when this version cannot be patched now.
function Build-Patched([string]$Version) {
    $tag = "v$Version"
    $tagCommit = ((Invoke-RepoGit @('rev-parse', "refs/tags/$tag^{commit}") -AllowFailure).Output | Select-Object -First 1)
    if (-not $tagCommit -or $tagCommit -notmatch '^[0-9a-f]{40}$') {
        Show-NoticeOnce "tag-$tag" "Cage $Version 无法套用修复" "上游仓库没有版本标签 $tag，暂时保留官方原版后台。"
        return $null
    }
    $patches = Get-Patches
    $keySource = ($tagCommit + ' ' + ($patches -join ' '))
    $key = [BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash([Text.Encoding]::UTF8.GetBytes($keySource))).Replace('-', '').Substring(0, 12).ToLowerInvariant()
    $out = Join-Path $Builds "$Version-$key"
    if (Test-Path (Join-Path $out 'cage.exe')) { return $out }
    $failed = "$out.failed"
    if ((Test-Path $failed) -and (Get-Item $failed).LastWriteTime -gt (Get-Date).AddHours(-12)) {
        Write-Log "build $Version-$key failed recently; retrying after 12 hours"
        return $null
    }

    Write-Log "building patched backend for $tag ($key)"
    New-Item -ItemType Directory -Path $Builds -Force | Out-Null
    if (Test-Path $Work) { Invoke-RepoGit @('worktree', 'remove', '--force', $Work) -AllowFailure | Out-Null; Remove-Item $Work -Recurse -Force -ErrorAction SilentlyContinue }
    Invoke-RepoGit @('worktree', 'prune') | Out-Null
    Invoke-RepoGit @('worktree', 'add', '--detach', $Work, $tagCommit) | Out-Null
    try {
        $applied = @()
        foreach ($patch in $patches) {
            if ((Invoke-WorkGit @('cat-file', '-e', "$patch^{commit}") -AllowFailure).Code -ne 0) {
                Set-Content -LiteralPath $failed -Value "missing $patch"
                Show-NoticeOnce "missing-$patch" "Cage 修复清单有误" "patches.txt 中的提交 $($patch.Substring(0,8)) 在仓库中不存在，已保留官方原版后台。"
                return $null
            }
            if ((Invoke-WorkGit @('merge-base', '--is-ancestor', $patch, 'HEAD') -AllowFailure).Code -eq 0) { Write-Log "  $($patch.Substring(0,8)) already in $tag"; continue }
            $pick = Invoke-WorkGit @('cherry-pick', '-x', '--allow-empty', $patch) -AllowFailure
            if ($pick.Code -ne 0) {
                $status = (Invoke-WorkGit @('status', '--porcelain')).Output
                if (-not $status) { Invoke-WorkGit @('cherry-pick', '--skip') | Out-Null; Write-Log "  $($patch.Substring(0,8)) already made upstream"; continue }
                Invoke-WorkGit @('cherry-pick', '--abort') -AllowFailure | Out-Null
                Set-Content -LiteralPath $failed -Value "conflict $patch"
                Show-NoticeOnce "conflict-$Version-$key" "Cage 修复无法套用到 $tag" "补丁 $($patch.Substring(0,8)) 与新版本冲突，已保留官方原版后台；需要人工调整补丁。"
                return $null
            }
            if ((Invoke-WorkGit @('diff', '--quiet', 'HEAD~1', 'HEAD') -AllowFailure).Code -eq 0) { Invoke-WorkGit @('reset', '-q', '--hard', 'HEAD~1') | Out-Null; Write-Log "  $($patch.Substring(0,8)) already made upstream"; continue }
            $applied += $patch
            Write-Log "  applied $($patch.Substring(0,8))"
        }
        $bash = (Get-Command bash -ErrorAction Stop).Source
        $script = (Join-Path $Repo '.cage-fork\patcher\build-cage-backend.sh') -replace '\\', '/'
        $staging = "$out.partial"
        if (Test-Path $staging) { Remove-Item $staging -Recurse -Force }
        $build = Invoke-Native $bash @($script, ($Work -replace '\\', '/'), ($staging -replace '\\', '/')) -AllowFailure
        Add-Content -LiteralPath $LogFile -Value ($build.Output | Select-Object -Last 30) -Encoding UTF8
        if ($build.Code -ne 0 -or -not (Test-Path (Join-Path $staging 'cage.exe'))) {
            Set-Content -LiteralPath $failed -Value "build exit $($build.Code)"
            Show-NoticeOnce "build-$Version-$key" "Cage 修复版编译失败（$tag）" '已保留官方原版后台，12 小时后自动重试，详情见 cage-patcher.log。'
            return $null
        }
        $patchedCommit = ((Invoke-WorkGit @('rev-parse', 'HEAD')).Output | Select-Object -First 1)
        $push = Invoke-WorkGit @('push', '--force', 'origin', "HEAD:refs/heads/$tag-patched") -AllowFailure
        if ($push.Code -ne 0) { Write-Log "  push $tag-patched failed: $(($push.Output | Select-Object -Last 1))" }
        $info = [ordered]@{ version = $Version; tag = $tag; tag_commit = $tagCommit; patched_commit = $patchedCommit; applied = $applied; sha256 = (Get-Sha256 (Join-Path $staging 'cage.exe')); built = (Get-Date).ToString('o') }
        Write-Utf8NoBom (Join-Path $staging 'build.json') ($info | ConvertTo-Json)
        Move-Item $staging $out
        Remove-Item $failed -Force -ErrorAction SilentlyContinue
        Write-Log "built $out"
        return $out
    } finally {
        Invoke-RepoGit @('worktree', 'remove', '--force', $Work) -AllowFailure | Out-Null
        Remove-Item $Work -Recurse -Force -ErrorAction SilentlyContinue
        Invoke-RepoGit @('worktree', 'prune') -AllowFailure | Out-Null
    }
}

function Get-ServeProcesses {
    @(Get-CimInstance Win32_Process -Filter "Name='cage.exe'" | Where-Object { $_.CommandLine -match '\sserve(\s|$)' })
}

# The signed original for the installed version, kept inside the build folder.
function Get-OfficialCopy([string]$Out, [string]$Version, [string]$Current) {
    $copy = Join-Path $Out 'cage.official.exe'
    if (Test-OfficialSignature $Backend) {
        if (-not (Test-Path $copy) -or (Get-Sha256 $copy) -ne $Current) { Copy-Item -LiteralPath $Backend -Destination $copy -Force }
        return $copy
    }
    if ((Test-Path $copy) -and (Test-OfficialSignature $copy)) { return $copy }
    # A changed patch list makes a new build folder while the previous rebuild
    # of the same version is installed: reuse the original it recorded.
    $record = Read-Record
    if ($record -and $record.patched_sha256 -eq $Current -and $record.official -and (Test-Path -LiteralPath $record.official) -and
        (Split-Path (Split-Path $record.official -Parent) -Leaf) -like "$Version-*" -and
        (Get-Sha256 $record.official) -eq $record.official_sha256 -and (Test-OfficialSignature $record.official)) {
        Copy-Item -LiteralPath $record.official -Destination $copy -Force
        return $copy
    }
    return $null
}

function Write-Record([string]$PatchedSha, [string]$OfficialCopy) {
    $record = [ordered]@{
        version = 1; backend = $Backend; patched_sha256 = $PatchedSha
        official = $OfficialCopy; official_sha256 = (Get-Sha256 $OfficialCopy); trash = $Trash
    }
    # Replace in one step: the backend may read it at any moment.
    Write-Utf8NoBom "$RecordFile.tmp" ($record | ConvertTo-Json)
    Move-Item -LiteralPath "$RecordFile.tmp" -Destination $RecordFile -Force
}

function Switch-Backend([string]$Patched, [string]$PatchedSha) {
    New-Item -ItemType Directory -Path $Trash -Force | Out-Null
    $aside = Join-Path $Trash ('cage-{0}.exe' -f (Get-Date).Ticks)
    # A running image can be renamed on the same volume; processes keep running.
    Move-Item -LiteralPath $Backend -Destination $aside
    try {
        Copy-Item -LiteralPath $Patched -Destination "$Backend.patched-tmp" -Force
        Move-Item -LiteralPath "$Backend.patched-tmp" -Destination $Backend
        if ((Get-Sha256 $Backend) -ne $PatchedSha) { throw 'installed copy does not match the build' }
    } catch {
        Remove-Item -LiteralPath $Backend, "$Backend.patched-tmp" -Force -ErrorAction SilentlyContinue
        Move-Item -LiteralPath $aside -Destination $Backend
        throw
    }
}

function Install-Patched([string]$Out, [string]$Version) {
    $patched = Join-Path $Out 'cage.exe'
    $patchedSha = Get-Sha256 $patched
    if (-not (Test-Path -LiteralPath $Backend)) {
        $record = Read-Record
        if ($record -and $record.official -and (Test-Path -LiteralPath $record.official) -and (Get-Sha256 $record.official) -eq $record.official_sha256) {
            Copy-Item -LiteralPath $record.official -Destination $Backend
            Write-Log 'resources\cage.exe was missing; restored the recorded signed original'
        } else {
            Show-NoticeOnce "missing-backend-$Version" 'Cage 后台文件缺失' 'resources\cage.exe 不存在且没有可用的官方副本，请重新安装 Cage。'
            return
        }
    }
    $current = Get-Sha256 $Backend
    $official = Get-OfficialCopy $Out $Version $current
    if ($current -eq $patchedSha) {
        if ($official) { Write-Record $patchedSha $official }
        Write-Log "installed backend is already the patched $Version build"
        return
    }
    $pending = Join-Path $CageProfile 'updates\download-resume\Cage-setup.exe'
    if (Test-Path $pending) {
        $pendingVersion = (Get-Item $pending).VersionInfo.ProductVersion
        $newer = $false
        try { $newer = [version](($pendingVersion -split '[-+]')[0]) -gt [version](($Version -split '[-+]')[0]) } catch { }
        if ($newer) { Write-Log "update $pendingVersion is downloaded and waiting to install; keeping the signed original"; return }
    }
    if (-not $official) {
        Show-NoticeOnce "unknown-$current" 'Cage 后台来源不明' '当前 resources\cage.exe 既不是官方签名版，也不是已记录的修复版，未替换。重新安装 Cage 官方版本后会自动套用修复。'
        return
    }
    # After a downloaded update was not installed, the restored original is in
    # place while Cage still runs this very build from the trash directory.
    $runningPatched = (Test-Path $Trash) -and [bool](Get-ChildItem $Trash -File | Where-Object { (Test-InUse $_.FullName) -and (Get-Sha256 $_.FullName) -eq $patchedSha })
    $serve = Get-ServeProcesses
    if (-not $serve -or $runningPatched) {
        Switch-Backend $patched $patchedSha
        Write-Record $patchedSha $official
        Write-Log "installed patched backend $Version ($($patchedSha.Substring(0,12)))"
        return
    }
    # Cage runs the backend in this folder, and its CLI only controls the
    # service started from the same file: stop through the current file first.
    $started = $serve | ForEach-Object { $_.CreationDate } | Sort-Object | Select-Object -First 1
    if ($NoRestart -or $started -lt (Get-Date).AddMinutes(-20)) {
        Show-NoticeOnce "ready-$patchedSha" "Cage $Version 修复版已就绪" '退出 Cage 后会在 30 分钟内自动换上；也可以现在退出 Cage，稍后再打开。'
        return
    }
    Write-Log 'Cage started within 20 minutes (likely after an update); restarting it on the patched backend'
    $stop = Invoke-Native $Backend @('stop') -AllowFailure
    if ($stop.Code -ne 0) {
        Show-NoticeOnce "stop-$patchedSha" "Cage $Version 修复版未能换上" "停止 Cage 失败：$(($stop.Output | Select-Object -Last 1))。退出 Cage 后会自动换上。"
        return
    }
    Switch-Backend $patched $patchedSha
    Write-Record $patchedSha $official
    Write-Log "installed patched backend $Version ($($patchedSha.Substring(0,12)))"
    $start = Invoke-Native $Backend @('start') -AllowFailure
    if ($start.Code -eq 0) { Show-Notice 'Cage 已换上修复版' "Cage $Version 已带上 fork 的修复并重新启动。" }
    else { Show-Notice 'Cage 修复版已换上，但重新启动失败' '请手动打开 Cage。' }
}

function Clear-Leftovers {
    if (Test-Path $Trash) { Get-ChildItem $Trash -File | ForEach-Object { Remove-Item $_.FullName -Force -ErrorAction SilentlyContinue } }
    if (Test-Path $Builds) {
        $record = Read-Record
        $keep = if ($record -and $record.official) { Split-Path $record.official -Parent } else { '' }
        Get-ChildItem $Builds -Directory | Where-Object { $_.Name -like '*.partial' -and $_.LastWriteTime -lt (Get-Date).AddHours(-3) } | Remove-Item -Recurse -Force -ErrorAction SilentlyContinue
        Get-ChildItem $Builds -Directory | Where-Object { $_.Name -notlike '*.partial' -and $_.FullName -ne $keep } |
            Sort-Object LastWriteTime -Descending | Select-Object -Skip 2 | Remove-Item -Recurse -Force -ErrorAction SilentlyContinue
    }
}

try { [Console]::OutputEncoding = [Text.Encoding]::UTF8 } catch { }
# Task Scheduler starts without the shell's proxy variables. git, npm and Go
# read these, so follow the Windows proxy setting when none is set.
if (-not $env:HTTPS_PROXY -and -not $env:https_proxy) {
    $internet = Get-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Internet Settings' -ErrorAction SilentlyContinue
    if ($internet -and $internet.ProxyEnable -eq 1 -and $internet.ProxyServer) {
        $server = $internet.ProxyServer
        if ($server -match '(?:^|;)https=([^;]+)') { $server = $Matches[1] } elseif ($server -match '(?:^|;)http=([^;]+)') { $server = $Matches[1] }
        if ($server -notmatch '://') { $server = "http://$server" }
        $env:HTTPS_PROXY = $server; $env:HTTP_PROXY = $server; $env:NO_PROXY = 'localhost,127.0.0.1'
    }
}
$mutex = [Threading.Mutex]::new($false, 'Global\CageForkPatcher')
if (-not $mutex.WaitOne(0)) { Write-Host 'another patcher run is in progress'; exit 0 }
try {
    Write-Log '--- run'
    if (Test-InstallationBusy) { Write-Log 'a Cage installation or update is in progress; trying again next run'; exit 0 }
    Initialize-Repository
    if (-not $NoSync) {
        try { Sync-Fork } catch { Show-Notice 'Cage fork 同步失败' $_.Exception.Message }
    }
    $version = (Get-Content -LiteralPath (Join-Path $Install 'version.txt') -Raw).Trim()
    $out = Build-Patched $version
    if ($out) { Install-Patched $out $version }
    Clear-Leftovers
    Write-Log '--- done'
    exit 0
} catch {
    Write-Log "ERROR $($_.Exception.Message)"
    exit 1
} finally {
    $mutex.ReleaseMutex(); $mutex.Dispose()
}
