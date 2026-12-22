@echo off
cd /d "%~dp0" || exit /b 1
set "GIN_MODE=release"
if not defined OPENQZ_REMOTE_CONFIG set "OPENQZ_REMOTE_CONFIG=%CD%\remote-acme.json"
openqz.exe
