<#
Registers the "Cage Fork Patcher" scheduled task for the current user: at
logon and every 30 minutes it runs cage-patcher.ps1 from the patcher's own
clone (F:\AI\Tools\cage-patcher\repo), so it always uses the fork's latest
scripts and patch list. Run once; -Uninstall removes the task.
#>
param([switch]$Uninstall)
$ErrorActionPreference = 'Stop'
$TaskName = 'Cage Fork Patcher'
$Launcher = 'F:\AI\Tools\cage-patcher\repo\.cage-fork\patcher\run-hidden.vbs'

if ($Uninstall) {
    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false -ErrorAction SilentlyContinue
    Write-Host "Removed scheduled task '$TaskName'."
    return
}
if (-not (Test-Path $Launcher)) { throw "Run cage-patcher.ps1 once first so that it clones the fork to $(Split-Path (Split-Path (Split-Path $Launcher)))." }
$user = [Security.Principal.WindowsIdentity]::GetCurrent().Name
$action = New-ScheduledTaskAction -Execute 'wscript.exe' -Argument ('"{0}"' -f $Launcher)
$logon = New-ScheduledTaskTrigger -AtLogOn -User $user
$logon.Delay = 'PT2M'
$repeat = New-ScheduledTaskTrigger -Once -At (Get-Date).Date -RepetitionInterval (New-TimeSpan -Minutes 30)
$settings = New-ScheduledTaskSettingsSet -StartWhenAvailable -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -MultipleInstances IgnoreNew -ExecutionTimeLimit (New-TimeSpan -Hours 1)
$principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Limited
Register-ScheduledTask -TaskName $TaskName -Action $action -Trigger @($logon, $repeat) -Settings $settings -Principal $principal -Description 'Keeps the CyberShadowX/Claude-Cage fork synced with upstream and the local Cage backend patched.' -Force | Out-Null
Write-Host "Registered scheduled task '$TaskName' (at logon and every 30 minutes)."
