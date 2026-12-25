@echo off
setlocal
cd /d "%~dp0"

echo [1/2] Building app frontend...
pushd frontend
call npm run build
if errorlevel 1 (
  popd
  echo [ERROR] Frontend build failed! Stopping.
  exit /b 1
)
popd

echo [2/2] Starting Flintway Desktop App...
go run .
