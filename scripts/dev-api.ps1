# Starts Docker (Postgres + Redis), builds the binaries into services\api\bin\,
# migrates, seeds, then runs the API.
# Run the worker in a second terminal with:  scripts\dev-worker.ps1
#   powershell -ExecutionPolicy Bypass -File scripts\dev-api.ps1
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$api = Join-Path $root "services\api"

if (-not (Test-Path (Join-Path $api ".env"))) {
    throw "services\api\.env is missing. Copy services\api\.env.example to .env and fill in the secrets."
}

Push-Location $root
try {
    docker compose up -d --wait
    if ($LASTEXITCODE -ne 0) { throw "docker compose failed (is Docker Desktop running?)" }
} finally { Pop-Location }

& (Join-Path $PSScriptRoot "build-api.ps1") api migrate seed

Push-Location $api
try {
    .\bin\migrate.exe up
    if ($LASTEXITCODE -ne 0) { throw "migrate failed" }
    .\bin\seed.exe
    if ($LASTEXITCODE -ne 0) { throw "seed failed" }
    .\bin\api.exe
} finally { Pop-Location }
