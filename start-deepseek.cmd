@echo off
setlocal
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\start-deepseek.ps1"
if errorlevel 1 (
  echo.
  echo OfferPilot failed to start. Review the message above.
  pause
)
