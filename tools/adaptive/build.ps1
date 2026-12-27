[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Builds,
    [Parameter(Mandatory)][string]$Runtime,
    [ValidateSet("JP", "CN")][string[]]$Regions = @("JP", "CN")
)
$ErrorActionPreference = 'Stop'
$repo = [System.IO.Path]::GetFullPath((Join-Path $PSScriptRoot "../.."))
$root = (Resolve-Path -LiteralPath $Builds).ProviderPath
$runtimeFile = (Resolve-Path -LiteralPath $Runtime).ProviderPath
$runtimeHash = (Get-FileHash -LiteralPath $runtimeFile -Algorithm SHA256).Hash.ToLowerInvariant()
$env:CGO_ENABLED = "0"
$env:GOMAXPROCS = "2"
Push-Location -LiteralPath $repo
try {
    foreach ($tag in $Regions) {
        $out = Join-Path $root $tag
        $name = if ($tag -eq "JP") {"日服汉化.exe"} else {"国服反和谐.exe"}
        $resources = Join-Path $out "resources.pack"
        $resHash = (Get-FileHash -LiteralPath $resources -Algorithm SHA256).Hash.ToLowerInvariant()
        $flags = "-s -w -X main.region=$tag -X main.resourcesHash=$resHash -X main.runtimeHash=$runtimeHash"
        go build -trimpath -buildvcs=false -ldflags $flags -o (Join-Path $out $name) ./cmd/stella-adaptive
        if ($LASTEXITCODE -ne 0) { throw "编译 $tag 失败" }
        Copy-Item -LiteralPath $runtimeFile -Destination (Join-Path $out 'runtime.pack') -Force
        [pscustomobject]@{Region=$tag; Runtime=$runtimeHash; Resources=$resHash; Exe=(Get-FileHash -LiteralPath (Join-Path $out $name)).Hash.ToLowerInvariant()} | ConvertTo-Json -Compress
    }
} finally {
    Pop-Location
}
