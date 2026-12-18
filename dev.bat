@echo off
setlocal enabledelayedexpansion
for /f %%i in ('git rev-parse --short HEAD 2^>nul') do set GIT_SHA=%%i
if "%GIT_SHA%"=="" set GIT_SHA=dev

echo [GoldSignal] Starting dev mode (GIT_SHA=%GIT_SHA%)...
docker compose -f docker-compose.yml -f docker-compose.dev.yml up -d --build --wait
if errorlevel 1 (
    echo [ERROR] Failed to start dev containers. Run logs.bat to inspect.
    exit /b 1
)

echo.
echo Frontend http://localhost:3000, Backend http://localhost:8088, AI http://localhost:8000
echo.
docker compose -f docker-compose.yml -f docker-compose.dev.yml ps
echo.
echo === Last 30 log lines ===
docker compose -f docker-compose.yml -f docker-compose.dev.yml logs --tail 30
