@echo off
setlocal
title OfferPilot Verification

powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\test-offerpilot.ps1"
set "TEST_EXIT_CODE=%ERRORLEVEL%"

echo.
if not "%TEST_EXIT_CODE%"=="0" (
  echo OfferPilot verification failed. Review the output and log above.
) else (
  echo OfferPilot verification completed successfully.
)
pause
exit /b %TEST_EXIT_CODE%
