$ErrorActionPreference = "Stop"

$Root = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location -LiteralPath $Root

function Get-EnvValue {
    param([string]$Key, [string]$Default)
    $envFile = Join-Path $Root ".env"
    if (Test-Path -LiteralPath $envFile) {
        foreach ($line in Get-Content -LiteralPath $envFile) {
            if ($line -match "^\s*$Key\s*=\s*(.+?)\s*$") {
                $value = $Matches[1].Trim().Trim('"').Trim("'")
                if ($value) { return $value }
            }
        }
    }
    return $Default
}

$FrontendPort = Get-EnvValue -Key "FRONTEND_PORT" -Default "3000"
$AppUrl = "http://localhost:$FrontendPort"

Write-Host "=== GoldSignal ===" -ForegroundColor Cyan
Write-Host "Workspace: $Root"

$docker = Get-Command docker -ErrorAction SilentlyContinue
if (-not $docker) {
    throw "Docker is not installed or is not on PATH."
}
docker info --format '{{.ServerVersion}}' 2>$null | Out-Null
if ($LASTEXITCODE -ne 0) {
    throw "Docker daemon is not running. Start Docker Desktop and click the shortcut again."
}

Write-Host "Starting containers (docker compose up -d --build)..."
docker compose up -d --build
if ($LASTEXITCODE -ne 0) {
    throw "docker compose up failed. Run 'docker compose logs' to inspect the error."
}

$settings = Get-EnvValue -Key "FRONTEND_PORT" -Default "3000"
$backendPort = Get-EnvValue -Key "BACKEND_PORT" -Default "8080"
$aiPort = Get-EnvValue -Key "AI_PORT" -Default "8000"

$targets = @(
    @{ Name = 'frontend'; Url = "http://localhost:$settings/health" },
    @{ Name = 'backend'; Url = "http://localhost:$backendPort/health" },
    @{ Name = 'ai'; Url = "http://localhost:$aiPort/health" }
)

Write-Host "Waiting for services to become healthy..."
$Deadline = (Get-Date).AddSeconds(240)
$Ready = $false
do {
    $allHealthy = $true
    foreach ($target in $targets) {
        try {
            $response = Invoke-WebRequest -Uri $target.Url -UseBasicParsing -TimeoutSec 3 -ErrorAction Stop
            if ($response.StatusCode -ne 200) { $allHealthy = $false }
        } catch {
            $allHealthy = $false
        }
    }
    if ($allHealthy) { $Ready = $true; break }
    Start-Sleep -Seconds 2
} while ((Get-Date) -lt $Deadline)

if (-not $Ready) {
    docker compose ps
    throw "Services did not become healthy within 240 seconds. Run 'docker compose logs' to inspect."
}

Write-Host ""
Write-Host "GoldSignal is running:" -ForegroundColor Green
Write-Host "  Dashboard: $AppUrl"
Write-Host "  Backend:   http://localhost:$(Get-EnvValue -Key 'BACKEND_PORT' -Default '8080')/health"
Write-Host "  AI:        http://localhost:$(Get-EnvValue -Key 'AI_PORT' -Default '8000')/health"
Write-Host ""
Write-Host "Useful commands (run in this window):"
Write-Host "  docker compose ps        - container status"
Write-Host "  docker compose logs -f   - follow logs"
Write-Host "  docker compose down      - stop the stack"
Write-Host ""

Start-Process $AppUrl
