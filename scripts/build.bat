@echo off
setlocal
cd /d "%~dp0\.."

echo [Rclone Easy] Dang bien dich cho Windows 11 (x64)...
if not exist dist mkdir dist

set GOOS=windows
set GOARCH=amd64
set CGO_ENABLED=0

go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist\rclone-easy.exe .
if errorlevel 1 (
    echo [LOI] Bien dich that bai!
    exit /b 1
)

echo [OK] Da tao file: dist\rclone-easy.exe
endlocal
