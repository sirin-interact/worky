@echo off
setlocal
cd /d "%~dp0"
set "NODE=..\desktop\src-tauri\target\debug\mobile\node.exe"
if not exist "%NODE%" goto failed
"%NODE%" server/start-desktop.mjs
if not errorlevel 1 exit /b
:failed
echo Build Worky Desktop and workyd first. See apps/mobile/README.md
pause
