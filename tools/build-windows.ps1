#Requires -Version 7.0
[CmdletBinding()]
param(
    [ValidatePattern('^(preview|v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*))$')][string]$Version = 'preview',
    [string]$DiagnosticsOrigin = '',
    [string]$DiagnosticsDisclosure = '',
    [string]$OutFile = (Join-Path $PSScriptRoot "../build/NoyaBox-$Version.exe")
)
$ErrorActionPreference = 'Stop'
$destination = [IO.Path]::GetFullPath($OutFile, $PWD.Path)
$previousCGO = $env:CGO_ENABLED
$previousGoFlags = $env:GOFLAGS
$previousFlags = $env:MYGO_LDFLAGS
$previousInspector = $env:MYGO_INSPECTOR
Push-Location (Split-Path $PSScriptRoot)
try {
    $env:CGO_ENABLED = '0'
    # MyGo merges all GOFLAGS tag lists, even if the last one looks production-only.
    if ($previousGoFlags -match '(?:^|\s)--?tags=') { throw 'Clear custom GOFLAGS build tags before packaging.' }
    $env:MYGO_INSPECTOR = $null
    # Inspect the pinned renderer without modifying the module cache or creating a test GPU device.
    go run ./tools/diagnostic-overlay
    if ($LASTEXITCODE) { throw 'Renderer adapter preparation failed' }
    $env:GOFLAGS = "$previousGoFlags -modfile=build/renderer.mod -tags=diagnostic_renderer".Trim()
    # Match the unbundled launcher's single-instance key, including pre-rename builds.
    $env:MYGO_LDFLAGS = "-X github.com/egoist/mygo.packageIdentifier= -X github.com/stellasora-cafe/noyabox/toolbox.buildVersion=$Version"
    # Only non-secret, reviewed release inputs. A missing pair disables intake.
    if ($DiagnosticsOrigin -or $DiagnosticsDisclosure) {
        if ($Version -cnotmatch '^v\d{1,4}\.\d{1,4}\.\d{1,4}$' -or
            $DiagnosticsOrigin -cnotmatch '\Ahttps://(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}\z' -or
            [string]::IsNullOrWhiteSpace($DiagnosticsDisclosure) -or $DiagnosticsDisclosure.Length -gt 1500 -or
            $DiagnosticsDisclosure -match 'chat\s*gpt|open\s*ai|cloud\s*flare' -or
            $DiagnosticsDisclosure -match '[\x00-\x1f\x22\x27\x7f]') {
            throw 'Diagnostics requires a v-tag, HTTPS origin and reviewed single-line public disclosure.'
        }
        $prefix = 'github.com/stellasora-cafe/noyabox/internal/diagnostics'
        $env:MYGO_LDFLAGS += " -X $prefix.Endpoint=$DiagnosticsOrigin -X '$prefix.Disclosure=$DiagnosticsDisclosure'"
    }
    $resourceVersion = if ($Version -eq 'preview') { '0.0.0' } else { $Version.TrimStart('v') }
    go tool mygo build -platform windows/amd64 -skip-installer -version $resourceVersion -o build/windows-app
    if ($LASTEXITCODE) { throw 'Windows build failed' }
    $exe = 'build/windows-app/windows-amd64/NoyaBox.exe'
    $metadata = go version -m $exe
    if ($LASTEXITCODE -or !($metadata -cmatch '^\s*build\s+-tags=diagnostic_renderer,mygo_nodownload,mygo_noinspector$')) {
        throw 'Unexpected release tags. Refusing to copy the Windows build.'
    }
    $null = [IO.Directory]::CreateDirectory((Split-Path $destination))
    Copy-Item -LiteralPath $exe -Destination $destination -Force
} finally {
    $env:MYGO_INSPECTOR = $previousInspector
    $env:CGO_ENABLED = $previousCGO
    $env:GOFLAGS = $previousGoFlags
    $env:MYGO_LDFLAGS = $previousFlags
    Pop-Location
}
