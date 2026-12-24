# Regenerates all generated code. Run from anywhere:
#   powershell -ExecutionPolicy Bypass -File scripts\gen.ps1
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$api = Join-Path $root "services\api"

Write-Host "sqlc generate (via Docker)..."
docker run --rm -v "${api}:/src" -w /src sqlc/sqlc:1.29.0 generate
if ($LASTEXITCODE -ne 0) { throw "sqlc failed" }

Write-Host "Syncing brand.json into the Go API..."
Copy-Item (Join-Path $root "packages\brand\brand.json") (Join-Path $api "internal\brand\brand.json") -Force

Write-Host "OpenAPI -> packages/types..."
Push-Location $root
try {
    npm run gen:types
    if ($LASTEXITCODE -ne 0) { throw "openapi-typescript failed" }
} finally { Pop-Location }

Write-Host "Done."
