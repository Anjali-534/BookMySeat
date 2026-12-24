# Runs all Go tests against the docker-compose Postgres/Redis.
#   powershell -ExecutionPolicy Bypass -File scripts\test-api.ps1
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Push-Location $root
try {
    docker compose up -d --wait
    if ($LASTEXITCODE -ne 0) { throw "docker compose up failed: is Docker Desktop running?" }
} finally { Pop-Location }

$env:TEST_DATABASE_URL = "postgres://bookmyseat:bookmyseat_dev_only@localhost:5434/bookmyseat_test?sslmode=disable"
$env:TEST_REDIS_URL = "redis://localhost:6380/15"
Push-Location (Join-Path $root "services\api")
try {
    go vet ./...
    if ($LASTEXITCODE -ne 0) { throw "go vet failed" }
    # -p 2: at most two test packages at once, so they do not all fight for CPU/RAM.
    go test ./... -count=1 -p 2 -timeout 30m
    if ($LASTEXITCODE -ne 0) { throw "tests failed" }
} finally { Pop-Location }
