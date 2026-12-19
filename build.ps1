$ErrorActionPreference = "Stop"

function Invoke-Step {
    param([string]$Label, [scriptblock]$Action)
    Write-Host "==> $Label"
    & $Action
    if ($LASTEXITCODE -ne 0) {
        throw "$Label failed with exit code $LASTEXITCODE"
    }
}

$prevGOOS = $env:GOOS
$prevGOARCH = $env:GOARCH

try {
    Invoke-Step "Building WASM (web/main.wasm)" {
        $env:GOOS = "js"
        $env:GOARCH = "wasm"
        go build -o web/main.wasm ./cmd/wasm
    }
}
finally {
    if ($null -ne $prevGOOS) { $env:GOOS = $prevGOOS } else { Remove-Item Env:GOOS -ErrorAction SilentlyContinue }
    if ($null -ne $prevGOARCH) { $env:GOARCH = $prevGOARCH } else { Remove-Item Env:GOARCH -ErrorAction SilentlyContinue }
}

Invoke-Step "Running tests" {
    go test ./... -count=1
}

Invoke-Step "Running go vet" {
    go vet ./...
}

Invoke-Step "Building desktop executable (relate.exe)" {
    go build -ldflags="-H=windowsgui" -o relate.exe ./cmd/desktop
}

Invoke-Step "Building CLI executable (relate-cli.exe)" {
    go build -o relate-cli.exe ./cmd/cli
}

Write-Host ""
Write-Host "Build artifacts:"
foreach ($path in @("web/main.wasm", "relate.exe", "relate-cli.exe")) {
    $item = Get-Item $path
    $sizeMB = "{0:N2} MB" -f ($item.Length / 1MB)
    Write-Host ("  {0,-22} {1,12} bytes ({2})" -f $path, $item.Length, $sizeMB)
}
