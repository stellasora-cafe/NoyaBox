[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$OutputRoot,
    [int]$JPFirst = 0,
    [int]$CNFirst = 0,
    [ValidateSet("JP", "CN")][string[]]$Regions = @("JP", "CN"),
    [ValidatePattern('^[0-9]+\.[0-9]+\.[0-9]+$')][string]$JPGame = '2.3.0',
    [ValidatePattern('^[0-9]+\.[0-9]+\.[0-9]+$')][string]$JPClient = '2.0.0',
    [ValidatePattern('^[0-9]+\.[0-9]+\.[0-9]+$')][string]$CNGame = '2.3.0',
    [ValidatePattern('^[0-9]+\.[0-9]+\.[0-9]+$')][string]$CNClient = '2.0.0'
)
$ErrorActionPreference = 'Stop'
$repo = [System.IO.Path]::GetFullPath((Join-Path $PSScriptRoot "../.."))
$dir = [System.IO.Path]::GetFullPath((Join-Path $OutputRoot ([DateTime]::UtcNow.ToString("yyyyMMdd-HHmmss-fff'Z'"))))
if (Test-Path -LiteralPath $dir) { throw '观察目录已存在' }
$null = New-Item -ItemType Directory -Path $dir
$overlay = Join-Path $dir 'overlay.json'
$rule = @{Replace=@{(Join-Path $repo 'jploc\official_observation_test.go')=(Join-Path $PSScriptRoot 'official.go.in')}}
$rule | ConvertTo-Json | Set-Content -LiteralPath $overlay -Encoding utf8
$request = @{}
if ($Regions -contains "JP") { $request.JP = @{game=$JPGame; client=$JPClient; first=$JPFirst} }
if ($Regions -contains "CN") { $request.CN = @{game=$CNGame; client=$CNClient; first=$CNFirst} }
$request | ConvertTo-Json | Set-Content -LiteralPath (Join-Path $dir 'request.json') -Encoding utf8
$env:STELLA_OBSERVATION = $dir
$env:CGO_ENABLED = '0'
$env:GOMAXPROCS = "2"
Push-Location -LiteralPath $repo
try {
    go test "-overlay=$overlay" -count=1 -run '^TestAdaptiveOfficialObservation$' -v ./jploc *> (Join-Path $dir 'observation.log')
    $rc = $LASTEXITCODE
    Write-Output $dir
    if ($rc -ne 0) {
        Get-Content -LiteralPath (Join-Path $dir 'observation.log') -Tail 15
        throw '官方清单未能完整核实，请使用新目录重试'
    }
    foreach ($tag in $request.Keys) {
        Get-Content -LiteralPath (Join-Path $dir "$tag\observation.json") -Raw | ConvertFrom-Json | ConvertTo-Json -Compress
    }
} finally { Pop-Location }
