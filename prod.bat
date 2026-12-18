@echo off
setlocal enabledelayedexpansion
for /f %%i in ('git rev-parse --short HEAD 2^>nul') do set GIT_SHA=%%i
if "%GIT_SHA%"=="" set GIT_SHA=prod

echo [GoldSignal] Starting production-like build (GIT_SHA=%GIT_SHA%)...
docker compose up -d --build --wait
if errorlevel 1 (
    echo [ERROR] Failed to start containers. Run docker compose logs to inspect.
    exit /b 1
)

echo.
echo Frontend http://localhost:3000, Backend http://localhost:8088, AI http://localhost:8000
echo.
docker compose ps
