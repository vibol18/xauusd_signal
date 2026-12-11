Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing

$script:Root = Split-Path -Parent $PSScriptRoot
$script:OutputQueue = [System.Collections.Concurrent.ConcurrentQueue[string]]::new()
$script:Busy = $false

function Add-Log {
    param([string]$Message)
    $script:OutputQueue.Enqueue("[{0}] {1}" -f (Get-Date).ToString('HH:mm:ss'), $Message)
}

function Drain-Log {
    $line = $null
    while ($script:OutputQueue.TryDequeue([ref]$line)) {
        $script:LogBox.AppendText($line + [Environment]::NewLine)
    }
    if ($script:LogBox.TextLength -gt 0) {
        $script:LogBox.SelectionStart = $script:LogBox.TextLength
        $script:LogBox.ScrollToCaret()
    }
}

function Set-Status {
    param([string]$Text, [string]$Color = 'Orange')
    $script:StatusLabel.Text = "  $Text"
    switch ($Color) {
        'Green' { $script:StatusLabel.ForeColor = [System.Drawing.Color]::Green }
        'Red' { $script:StatusLabel.ForeColor = [System.Drawing.Color]::Red }
        default { $script:StatusLabel.ForeColor = [System.Drawing.Color]::DarkOrange }
    }
}

function Set-Busy {
    param([bool]$Value)
    $script:Busy = $Value
    $script:StartButton.Enabled = -not $Value
    $script:StopButton.Enabled = -not $Value
    $script:RestartButton.Enabled = -not $Value
    $script:SetupButton.Enabled = -not $Value
}

function Run-Command {
    param(
        [string]$File,
        [string[]]$Arguments,
        [string]$WorkingDirectory,
        [int]$TimeoutSeconds = 900
    )
    $psi = New-Object System.Diagnostics.ProcessStartInfo
    $psi.FileName = $File
    $psi.Arguments = ($Arguments -join ' ')
    $psi.WorkingDirectory = $WorkingDirectory
    $psi.UseShellExecute = $false
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $psi.CreateNoWindow = $true
    $proc = New-Object System.Diagnostics.Process
    $proc.StartInfo = $psi
    Add-Log "> $File $($Arguments -join ' ')"
    $queue = $script:OutputQueue
    $handler = [System.Diagnostics.DataReceivedEventHandler] {
        param($sender, $eventArgs)
        if ($eventArgs.Data) { $queue.Enqueue($eventArgs.Data) }
    }.GetNewClosure()
    $proc.add_OutputDataReceived($handler)
    $proc.add_ErrorDataReceived($handler)
    $null = $proc.Start()
    $proc.BeginOutputReadLine()
    $proc.BeginErrorReadLine()
    $deadline = (Get-Date).AddSeconds($TimeoutSeconds)
    while (-not $proc.HasExited) {
        Drain-Log
        [System.Windows.Forms.Application]::DoEvents()
        if ((Get-Date) -gt $deadline) {
            $proc.Kill()
            Add-Log "timed out after $TimeoutSeconds s: $File"
            return -1
        }
        Start-Sleep -Milliseconds 100
    }
    $proc.WaitForExit()
    Start-Sleep -Milliseconds 200
    Drain-Log
    return $proc.ExitCode
}

function Test-Port {
    param([string]$Computer, [int]$Port, [int]$TimeoutMs = 500)
    try {
        $client = New-Object System.Net.Sockets.TcpClient
        $result = $client.BeginConnect($Computer, $Port, $null, $null)
        $connected = $result.AsyncWaitHandle.WaitOne($TimeoutMs)
        if ($connected) { $client.EndConnect($result) }
        $client.Close()
        return $connected
    } catch {
        return $false
    }
}

function Test-Http {
    param([string]$Url, [int]$TimeoutSec = 3)
    try {
        $response = Invoke-WebRequest -Uri $Url -UseBasicParsing -TimeoutSec $TimeoutSec
        return ($response.StatusCode -eq 200)
    } catch {
        return $false
    }
}

function Read-Env {
    $values = @{}
    $path = Join-Path $script:Root '.env'
    foreach ($line in (Get-Content -LiteralPath $path)) {
        if ($line -match '^\s*#') { continue }
        if ($line -match '^\s*([A-Za-z0-9_]+)\s*=\s*(.*)$') {
            $key = $Matches[1]
            $value = $Matches[2]
            $comment = $value.IndexOf(' #')
            if ($comment -ge 0) { $value = $value.Substring(0, $comment) }
            $values[$key] = $value.Trim()
        }
    }
    return $values
}

function Ensure-Mysql {
    $running = Get-Process -Name mysqld -ErrorAction SilentlyContinue
    if (-not $running) {
        $mysqld = 'C:\xampp\mysql\bin\mysqld.exe'
        if (-not (Test-Path -LiteralPath $mysqld)) {
            throw 'XAMPP MySQL not found at C:\xampp\mysql\bin\mysqld.exe'
        }
        Add-Log 'Starting XAMPP MariaDB...'
        $null = Start-Process -FilePath $mysqld -ArgumentList '--defaults-file=C:\xampp\mysql\bin\my.ini' -WorkingDirectory 'C:\xampp\mysql\bin' -WindowStyle Hidden
    } else {
        Add-Log 'XAMPP MariaDB is already running.'
    }
    for ($i = 0; $i -lt 60; $i++) {
        if (Test-Port '127.0.0.1' 3306) {
            Add-Log 'MariaDB reachable on 127.0.0.1:3306.'
            return
        }
        Start-Sleep -Milliseconds 500
        [System.Windows.Forms.Application]::DoEvents()
    }
    throw 'MariaDB did not become reachable on 127.0.0.1:3306'
}

function Setup-Mysql {
    $settings = Read-Env
    $db = $settings['MYSQL_DATABASE']
    $user = $settings['MYSQL_USER']
    $password = $settings['MYSQL_PASSWORD']
    $rootUser = $settings['MYSQL_ROOT_USER']
    $rootPassword = $settings['MYSQL_ROOT_PASSWORD']
    if (-not $db) { $db = 'xau_signals' }
    if (-not $user) { $user = 'xau' }
    if (-not $password) { $password = 'xau_local_dev' }
    if (-not $rootUser) { $rootUser = 'root' }
    if ($db -notmatch '^[A-Za-z0-9_]+$' -or $user -notmatch '^[A-Za-z0-9_]+$') {
        throw 'MYSQL_DATABASE and MYSQL_USER must contain only letters, digits and underscores.'
    }
    $escaped = $password -replace "'", "''"
    $sql = "CREATE DATABASE IF NOT EXISTS $db CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci; " +
           "CREATE USER IF NOT EXISTS '$user'@'%' IDENTIFIED BY '$escaped'; " +
           "CREATE USER IF NOT EXISTS '$user'@'localhost' IDENTIFIED BY '$escaped'; " +
           "GRANT ALL PRIVILEGES ON $db.* TO '$user'@'%'; " +
           "GRANT ALL PRIVILEGES ON $db.* TO '$user'@'localhost'; FLUSH PRIVILEGES;"
    $mysql = 'C:\xampp\mysql\bin\mysql.exe'
    $mysqlArgs = @('-u', $rootUser)
    if ($rootPassword) { $mysqlArgs += "-p$rootPassword" }
    $mysqlArgs += @('-e', "`"$sql`"")
    $code = Run-Command -File $mysql -Arguments $mysqlArgs -WorkingDirectory 'C:\xampp\mysql\bin'
    if ($code -ne 0) {
        throw 'Database setup failed. Check MYSQL_ROOT_USER / MYSQL_ROOT_PASSWORD in .env.'
    }
    Add-Log 'Database and user ready.'
}

function Wait-Endpoints {
    $settings = Read-Env
    $frontendPort = $settings['FRONTEND_PORT']; if (-not $frontendPort) { $frontendPort = '3000' }
    $backendPort = $settings['BACKEND_PORT']; if (-not $backendPort) { $backendPort = '8080' }
    $aiPort = $settings['AI_PORT']; if (-not $aiPort) { $aiPort = '8000' }
    $targets = @(
        @{ Name = 'frontend'; Url = "http://localhost:$frontendPort/health" },
        @{ Name = 'backend'; Url = "http://localhost:$backendPort/health" },
        @{ Name = 'ai'; Url = "http://localhost:$aiPort/health" }
    )
    $deadline = (Get-Date).AddSeconds(240)
    while ($true) {
        $pending = @()
        foreach ($target in $targets) {
            if (-not (Test-Http $target.Url)) { $pending += $target.Name }
        }
        if ($pending.Count -eq 0) {
            Add-Log 'All services healthy.'
            return $true
        }
        if ((Get-Date) -gt $deadline) {
            Add-Log "Timed out waiting for: $($pending -join ', '). Use View Logs for details."
            return $false
        }
        Start-Sleep -Seconds 2
        [System.Windows.Forms.Application]::DoEvents()
    }
}

function Start-All {
    if ($script:Busy) { return }
    Set-Busy $true
    Set-Status 'STARTING...' 'Orange'
    try {
        Ensure-Mysql
        Setup-Mysql
        $code = Run-Command -File 'docker' -Arguments @('compose', 'up', '-d', '--build') -WorkingDirectory $script:Root -TimeoutSeconds 1800
        if ($code -ne 0) {
            Set-Status 'START FAILED' 'Red'
            Add-Log "docker compose up failed (exit $code)."
            return
        }
        if (Wait-Endpoints) {
            Set-Status 'RUNNING' 'Green'
        } else {
            Set-Status 'CHECK LOGS' 'Orange'
        }
    } catch {
        Add-Log "ERROR: $($_.Exception.Message)"
        Set-Status 'ERROR' 'Red'
    } finally {
        Drain-Log
        Set-Busy $false
    }
}

function Stop-All {
    if ($script:Busy) { return }
    Set-Busy $true
    Set-Status 'STOPPING...' 'Orange'
    try {
        $code = Run-Command -File 'docker' -Arguments @('compose', 'down') -WorkingDirectory $script:Root -TimeoutSeconds 300
        if ($code -eq 0) {
            Set-Status 'STOPPED' 'Red'
        } else {
            Set-Status 'STOP FAILED' 'Red'
        }
    } catch {
        Add-Log "ERROR: $($_.Exception.Message)"
    } finally {
        Drain-Log
        Set-Busy $false
    }
}

function Check-Status {
    if ($script:Busy) { return }
    Set-Busy $true
    try {
        $code = Run-Command -File 'docker' -Arguments @('compose', 'ps') -WorkingDirectory $script:Root -TimeoutSeconds 120
        if ($code -ne 0) { Add-Log 'docker compose ps failed. Is Docker Desktop running?' }
        $settings = Read-Env
        $ports = @(
            @{ Name = 'frontend'; Port = $settings['FRONTEND_PORT'] },
            @{ Name = 'backend'; Port = $settings['BACKEND_PORT'] },
            @{ Name = 'ai'; Port = $settings['AI_PORT'] }
        )
        $healthy = 0
        foreach ($item in $ports) {
            $port = $item.Port
            if (-not $port) { continue }
            $ok = Test-Http "http://localhost:$port/health"
            Add-Log ("{0}: {1}" -f $item.Name, $(if ($ok) { 'healthy' } else { 'not responding' }))
            if ($ok) { $healthy++ }
        }
        if ($healthy -eq 3) { Set-Status 'RUNNING' 'Green' }
        elseif ($healthy -eq 0) { Set-Status 'STOPPED' 'Red' }
        else { Set-Status 'PARTIAL' 'Orange' }
    } catch {
        Add-Log "ERROR: $($_.Exception.Message)"
    } finally {
        Drain-Log
        Set-Busy $false
    }
}

$form = New-Object System.Windows.Forms.Form
$form.Text = 'GoldSignal Launcher - XAMPP MariaDB'
$form.Width = 780
$form.Height = 560
$form.StartPosition = 'CenterScreen'
$form.MinimumSize = [System.Drawing.Size]::new(640, 420)

$script:LogBox = New-Object System.Windows.Forms.RichTextBox
$script:LogBox.Dock = [System.Windows.Forms.DockStyle]::Fill
$script:LogBox.ReadOnly = $true
$script:LogBox.WordWrap = $false
$script:LogBox.Font = [System.Drawing.Font]::new('Consolas', 9)
$script:LogBox.BackColor = [System.Drawing.Color]::FromArgb(28, 28, 28)
$script:LogBox.ForeColor = [System.Drawing.Color]::FromArgb(225, 225, 225)
$form.Controls.Add($script:LogBox)

$script:StatusLabel = New-Object System.Windows.Forms.Label
$script:StatusLabel.Dock = [System.Windows.Forms.DockStyle]::Top
$script:StatusLabel.Height = 34
$script:StatusLabel.TextAlign = [System.Drawing.ContentAlignment]::MiddleLeft
$script:StatusLabel.Font = [System.Drawing.Font]::new('Segoe UI', 11, [System.Drawing.FontStyle]::Bold)
$script:StatusLabel.BackColor = [System.Drawing.Color]::FromArgb(245, 245, 245)
$script:StatusLabel.Text = '  STOPPED'
$script:StatusLabel.ForeColor = [System.Drawing.Color]::Red
$form.Controls.Add($script:StatusLabel)

$toolbar = New-Object System.Windows.Forms.FlowLayoutPanel
$toolbar.Dock = [System.Windows.Forms.DockStyle]::Top
$toolbar.Height = 48
$toolbar.Padding = [System.Windows.Forms.Padding]::new(8, 8, 8, 4)
$form.Controls.Add($toolbar)

function New-LauncherButton {
    param([string]$Text, [scriptblock]$Click, [int]$Width = 118)
    $button = New-Object System.Windows.Forms.Button
    $button.Text = $Text
    $button.Width = $Width
    $button.Height = 32
    $button.Margin = [System.Windows.Forms.Padding]::new(0, 0, 6, 0)
    $button.Add_Click($Click)
    return $button
}

$script:StartButton = New-LauncherButton 'Start All' { Start-All }
$script:StopButton = New-LauncherButton 'Stop All' { Stop-All }
$script:RestartButton = New-LauncherButton 'Restart' { Stop-All; Start-All }
$setupButton = New-LauncherButton 'Setup MySQL' { Setup-Mysql }
$statusButton = New-LauncherButton 'Check Status' { Check-Status }
$dashboardButton = New-LauncherButton 'Open Dashboard' {
    $settings = Read-Env
    $port = $settings['FRONTEND_PORT']; if (-not $port) { $port = '3000' }
    Start-Process "http://localhost:$port"
}
$logsButton = New-LauncherButton 'View Logs' {
    Start-Process -FilePath 'cmd.exe' -ArgumentList @('/k', "cd /d `"$script:Root`" && docker compose logs --tail=200")
}
$exitButton = New-LauncherButton 'Exit' { $form.Close() } 90
$script:SetupButton = $setupButton

$toolbar.Controls.AddRange(@(
    $script:StartButton, $script:StopButton, $script:RestartButton,
    $setupButton, $statusButton, $dashboardButton, $logsButton, $exitButton
))

$timer = New-Object System.Windows.Forms.Timer
$timer.Interval = 200
$timer.Add_Tick({ Drain-Log })
$timer.Start()

Add-Log 'Ready. Click Start All to launch GoldSignal against XAMPP MariaDB.'
$form.ShowDialog() | Out-Null
$timer.Stop()
