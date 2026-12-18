@echo off
setlocal
set /p CONFIRM=Type YES to delete Docker DB/Redis/model volumes (XAMPP MariaDB is untouched): 
if /i not "%CONFIRM%"=="YES" (
    echo Cancelled.
    exit /b 0
)
docker compose -f docker-compose.yml -f docker-compose.dev.yml down -v --remove-orphans
echo Volumes removed.
