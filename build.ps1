$ErrorActionPreference = "Stop"

$goos = go env GOOS
switch ($goos) {
  "windows" { $ext = "dll" }
  "darwin" { $ext = "dylib" }
  default { $ext = "so" }
}

New-Item -ItemType Directory -Force -Path dist | Out-Null
go test ./... -count=1
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

$env:CGO_ENABLED = "1"
go build -buildvcs=false -buildmode=c-shared -o "dist/usage-analytics.$ext" .
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host "Built dist/usage-analytics.$ext"
