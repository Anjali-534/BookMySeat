# Builds the binaries into services\api\bin\ and runs the background worker
# against the local .env.
#   powershell -ExecutionPolicy Bypass -File scripts\dev-worker.ps1
$ErrorActionPreference = "Stop"
$api = Join-Path (Split-Path -Parent $PSScriptRoot) "services\api"
& (Join-Path $PSScriptRoot "build-api.ps1") worker
Push-Location $api
try { .\bin\worker.exe } finally { Pop-Location }
