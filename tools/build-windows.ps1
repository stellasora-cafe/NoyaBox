#Requires -Version 7.0
[CmdletBinding()]
param(
    [ValidatePattern('^(preview|v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*))$')][string]$Version = 'preview',
    [string]$OutFile = (Join-Path $PSScriptRoot "../build/NoyaBox-$Version.exe")
)
$ErrorActionPreference = 'Stop'
$destination = [IO.Path]::GetFullPath($OutFile, $PWD.Path)
$previousCGO = $env:CGO_ENABLED
$previousFlags = $env:MYGO_LDFLAGS
Push-Location (Split-Path $PSScriptRoot)
try {
    $env:CGO_ENABLED = '0'
    # Match the unbundled launcher's single-instance key, including pre-rename builds.
    $env:MYGO_LDFLAGS = "-X github.com/egoist/mygo.packageIdentifier= -X github.com/stellasora-cafe/noyabox/toolbox.buildVersion=$Version"
    $resourceVersion = if ($Version -eq 'preview') { '0.0.0' } else { $Version.TrimStart('v') }
    go tool mygo build -platform windows/amd64 -skip-installer -version $resourceVersion -o build/windows-app
    if ($LASTEXITCODE) { throw 'Windows build failed' }
    $null = [IO.Directory]::CreateDirectory((Split-Path $destination))
    Copy-Item -LiteralPath 'build/windows-app/windows-amd64/NoyaBox.exe' -Destination $destination -Force
} finally {
    $env:CGO_ENABLED = $previousCGO
    $env:MYGO_LDFLAGS = $previousFlags
    Pop-Location
}
