@echo off
chcp 65001 >nul
setlocal enableextensions

REM SM4ZServer cross-platform build script
REM Outputs: Windows amd64 / Windows 386 / Linux amd64

set APP_NAME=SM4ZServer
set MAIN_PKG=./main.go
set LDFLAGS=-s -w

echo [1/3] Building Windows amd64 ...
set GOOS=windows
set GOARCH=amd64
go build -ldflags="%LDFLAGS%" -o "%APP_NAME%-windows-amd64.exe" %MAIN_PKG%
if errorlevel 1 goto :error

echo [2/3] Building Windows 386 ...
set GOOS=windows
set GOARCH=386
go build -ldflags="%LDFLAGS%" -o "%APP_NAME%-windows-386.exe" %MAIN_PKG%
if errorlevel 1 goto :error

echo [3/3] Building Linux amd64 ...
set GOOS=linux
set GOARCH=amd64
go build -ldflags="%LDFLAGS%" -o "%APP_NAME%-linux-amd64" %MAIN_PKG%
if errorlevel 1 goto :error

echo.
echo Build finished. Generated binaries:
dir /b "%APP_NAME%-windows-amd64.exe" "%APP_NAME%-windows-386.exe" "%APP_NAME%-linux-amd64"
endlocal
exit /b 0

:error
echo.
echo [ERROR] Build failed, see logs above.
endlocal
exit /b 1
