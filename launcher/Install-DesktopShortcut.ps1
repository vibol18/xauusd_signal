$root = Split-Path -Parent $PSScriptRoot
$desktop = [Environment]::GetFolderPath('Desktop')
$scriptPath = Join-Path $root 'launcher\GoldSignal.ps1'
$shortcutPath = Join-Path $desktop 'GoldSignal.lnk'
$shell = New-Object -ComObject WScript.Shell
$shortcut = $shell.CreateShortcut($shortcutPath)
$shortcut.TargetPath = "$env:WINDIR\System32\WindowsPowerShell\v1.0\powershell.exe"
$shortcut.Arguments = '-NoProfile -ExecutionPolicy Bypass -File "' + $scriptPath + '"'
$shortcut.WorkingDirectory = $root
$shortcut.Description = 'Start the GoldSignal stack against XAMPP MariaDB'
$shortcut.IconLocation = "$env:WINDIR\System32\shell32.dll,167"
$shortcut.Save()
Write-Host "Desktop shortcut created: $shortcutPath"
