' Starts cage-patcher.ps1 without a console window (used by Task Scheduler).
Dim shell, script
Set shell = CreateObject("WScript.Shell")
script = Replace(WScript.ScriptFullName, "run-hidden.vbs", "cage-patcher.ps1")
shell.Run "powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File """ & script & """", 0, True
