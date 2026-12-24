# Builds the API, worker, migrate and seed binaries into services\api\bin\
# (git-ignored). Windows gets .exe; set $env:GOOS to cross-compile.
#   powershell -ExecutionPolicy Bypass -File scripts\build-api.ps1
#   scripts\build-api.ps1 worker      # only some (a running .exe can't be overwritten)
param([string[]]$Commands = @("api", "worker", "migrate", "seed"))
$ErrorActionPreference = "Stop"
$api = Join-Path (Split-Path -Parent $PSScriptRoot) "services\api"
$ext = ""
if ((-not $env:GOOS -and $env:OS -eq "Windows_NT") -or $env:GOOS -eq "windows") { $ext = ".exe" }
Push-Location $api
try {
    New-Item -ItemType Directory -Force "bin" | Out-Null
    foreach ($cmd in $Commands) {
        go build -trimpath -o "bin/$cmd$ext" "./cmd/$cmd"
        if ($LASTEXITCODE -ne 0) { throw "go build ./cmd/$cmd failed" }
        Write-Host "built bin/$cmd$ext"
    }
} finally { Pop-Location }
