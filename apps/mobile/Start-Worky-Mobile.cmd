@echo off
setlocal
cd /d "%~dp0"
echo [1] Loopback API or private HTTPS proxy
echo [2] Galaxy USB (one authorized USB device)
choice /c 12 /n /m "Connection (1/2): "
if errorlevel 2 (
  node --experimental-strip-types server/launch.mjs --usb
) else (
  node --experimental-strip-types server/launch.mjs
)
if not errorlevel 1 exit /b
echo Check apps/mobile/README.md
pause
