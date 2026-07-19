@echo off
setlocal
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\run-qa-cafe.ps1" %*
exit /b %errorlevel%
