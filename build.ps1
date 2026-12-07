param(
    [ValidateSet("current", "windows-amd64", "linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "all")]
    [string]$Target = "current"
)

$ErrorActionPreference = "Stop"

Write-Host "[1/2] 构建 Vue 3 前端..." -ForegroundColor Cyan
pnpm --dir web build

function Build-One([string]$goos, [string]$goarch, [string]$outFile) {
    Write-Host "  -> 编译 $goos/$goarch => $outFile" -ForegroundColor Yellow
    $env:CGO_ENABLED = "0"
    $env:GOOS = $goos
    $env:GOARCH = $goarch
    go build -ldflags="-s -w" -o $outFile .
}

Write-Host "[2/2] 编译 Go 单文件可执行程序 (Target: $Target) ..." -ForegroundColor Cyan

if ($Target -eq "current") {
    $env:CGO_ENABLED = "0"
    Remove-Item Env:GOOS -ErrorAction SilentlyContinue
    Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
    go build -ldflags="-s -w" -o cf-panel.exe .
    Write-Host "构建完成！运行 .\cf-panel.exe 后按终端输出的访问地址打开浏览器" -ForegroundColor Green
    exit 0
}

New-Item -ItemType Directory -Force -Path dist | Out-Null

$matrix = @{
    "windows-amd64" = @("windows", "amd64", "dist\cf-panel-windows-amd64.exe")
    "linux-amd64"   = @("linux",   "amd64", "dist\cf-panel-linux-amd64")
    "linux-arm64"   = @("linux",   "arm64", "dist\cf-panel-linux-arm64")
    "darwin-amd64"  = @("darwin",  "amd64", "dist\cf-panel-darwin-amd64")
    "darwin-arm64"  = @("darwin",  "arm64", "dist\cf-panel-darwin-arm64")
}

if ($Target -eq "all") {
    foreach ($k in $matrix.Keys | Sort-Object) {
        $v = $matrix[$k]
        Build-One $v[0] $v[1] $v[2]
    }
} else {
    $v = $matrix[$Target]
    Build-One $v[0] $v[1] $v[2]
}

Remove-Item Env:GOOS -ErrorAction SilentlyContinue
Remove-Item Env:GOARCH -ErrorAction SilentlyContinue

Write-Host "构建完成！产物位于 dist\ 目录。" -ForegroundColor Green
