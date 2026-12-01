#Requires -Version 5.1
[CmdletBinding()]
param(
    [string]$RepoUrl = 'https://github.com/beichen24a1/StellaSoraTracker.git',
    [string]$Ref = 'main',
    [string]$Commit,
    [string]$LocalSource,
    [switch]$CheckOnly
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false
$projectRoot = Split-Path -Parent $PSScriptRoot
$vendor = Join-Path $projectRoot 'third_party/stellasora-tracker'
$gitExe = (Get-Command git -CommandType Application | Select-Object -First 1).Source
$syncedPaths = @('stellasora_toolkit/', 'LICENSE', 'pyproject.toml', 'docs/electron-protocol.json')
$portraitFolders = @('travelers', 'discs', 'emblems')
$portraitPaths = @($portraitFolders | ForEach-Object { "assets/$_/" })
$requiredMethods = @(
    'app.state', 'app.lifecycle', 'app.shutdown', 'home.summary',
    'records.query', 'records.capture', 'records.import', 'records.export', 'records.share',
    'affinity.read', 'affinity.load', 'roster.read', 'roster.load', 'calendar.get', 'calendar.refresh',
    'accounts.create', 'accounts.switch', 'accounts.rename', 'accounts.remove', 'accounts.merge',
    'uid.save', 'uid.read', 'processes.list', 'server.save', 'preferences.save', 'archive.backup',
    'resources.sync'
)

function Invoke-Git {
    $result = & $gitExe @args
    if ($LASTEXITCODE -ne 0) {
        throw "git $($args -join ' ') failed (exit $LASTEXITCODE)."
    }
    $result
}

function Test-Protocol([string]$Root) {
    $python = Get-Command python -All -CommandType Application -ErrorAction SilentlyContinue |
        Where-Object { $_.Source -notmatch '[/\\]Microsoft[/\\]WindowsApps[/\\]python\.exe$' } |
        Select-Object -First 1
    $pythonArgs = @()
    if (!$python) {
        $python = Get-Command py -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
        $pythonArgs = @('-3')
    }
    if (!$python) { throw 'Python 3 is required to parse desktop_engine.py (python or py -3).' }

    # Parse the source without importing it or starting the engine.
    $contractCheck = @'
import ast
import json
from pathlib import Path
import sys

root = Path(sys.argv[1])
required = set(sys.argv[2:])
source = root / "stellasora_toolkit" / "desktop_engine.py"
tree = ast.parse(source.read_bytes(), filename=str(source))
declared = set()
handled = set()

for node in tree.body:
    if isinstance(node, ast.Assign) and any(
        isinstance(target, ast.Name) and target.id == "METHODS" for target in node.targets
    ):
        value = node.value
        if isinstance(value, ast.Call) and isinstance(value.func, ast.Name):
            if value.func.id in {"frozenset", "set"} and len(value.args) == 1:
                value = value.args[0]
        declared = set(ast.literal_eval(value))

    if isinstance(node, ast.ClassDef) and node.name == "Engine":
        for dispatch in node.body:
            if not isinstance(dispatch, ast.FunctionDef) or dispatch.name != "dispatch":
                continue
            for branch in dispatch.body:
                while isinstance(branch, ast.If):
                    condition = branch.test
                    if isinstance(condition, ast.Compare) and isinstance(condition.left, ast.Name):
                        if condition.left.id == "method" and len(condition.ops) == 1:
                            operator, value = condition.ops[0], condition.comparators[0]
                            if isinstance(operator, ast.Eq) and isinstance(value, ast.Constant):
                                handled.add(value.value)
                            if isinstance(operator, ast.In) and isinstance(value, (ast.Tuple, ast.Set, ast.List)):
                                handled.update(ast.literal_eval(value))
                    if isinstance(condition, ast.Call) and isinstance(condition.func, ast.Attribute):
                        receiver = condition.func.value
                        if isinstance(receiver, ast.Name) and receiver.id == "method":
                            if condition.func.attr == "startswith" and len(condition.args) == 1:
                                prefix = ast.literal_eval(condition.args[0])
                                handled.update(name for name in declared if name.startswith(prefix))
                    branch = branch.orelse[0] if branch.orelse else None

protocol = json.loads((root / "docs" / "electron-protocol.json").read_text(encoding="utf-8-sig"))
documented = set(protocol["engineMethods"] + protocol["mainOnly"])
failed = False
for label, methods in [
    ("desktop_engine.py METHODS", declared),
    ("Engine.dispatch", handled),
    ("docs/electron-protocol.json", documented),
]:
    missing = required - methods
    if missing:
        failed = True
        print(f"Protocol contract changed in {label}. Missing required RPC methods:", file=sys.stderr)
        for name in sorted(missing):
            print(f"  - {name}", file=sys.stderr)
if failed:
    for name in sorted(declared - required):
        print(f"  + {name} (upstream-only RPC)", file=sys.stderr)
    sys.exit(1)
print(f"Protocol contract OK: {len(required)} required RPC methods.")
'@
    $contractCheck | & $python.Source @pythonArgs -B - $Root @requiredMethods
    if ($LASTEXITCODE -ne 0) { throw "Protocol contract check failed for $Root." }
}

function Get-VendorHashes([string]$Root) {
    $paths = @(
        Get-ChildItem -LiteralPath (Join-Path $Root 'stellasora_toolkit') -Recurse -Force -File |
            ForEach-Object { $_.FullName.Substring($Root.Length + 1).Replace('\', '/') } |
            Where-Object { $_ -notmatch '(^|/)__pycache__/|\.pyc$' }
        $syncedPaths | Where-Object { !$_.EndsWith('/') }
    )
    $hashes = [ordered]@{}
    foreach ($path in ($paths | Sort-Object)) {
        $hashes[$path] = (Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $Root $path)).Hash.ToLowerInvariant()
    }
    return $hashes
}

function Get-PortraitInventory([string]$Root) {
    $assets = Join-Path $Root 'assets'
    if (!(Test-Path -LiteralPath $assets -PathType Container)) { throw "Missing portrait directory: $assets." }
    $counts = [ordered]@{}
    foreach ($folder in $portraitFolders) { $counts[$folder] = 0 }
    $bytes = 0L
    $paths = @(
        foreach ($file in (Get-ChildItem -LiteralPath $assets -Recurse -Force -File)) {
            $path = $file.FullName.Substring($assets.Length + 1).Replace('\', '/')
            if ($path -cnotmatch '^(travelers|discs|emblems)/[1-9][0-9]*\.png$') {
                throw "Unexpected portrait path: $path."
            }
            $counts[$Matches[1]]++
            $bytes += $file.Length
            $path
        }
    )
    foreach ($folder in $portraitFolders) {
        if (!$counts[$folder]) { throw "Missing portraits in $assets/$folder." }
    }
    return @{ paths = $paths; counts = $counts; bytes = $bytes }
}

function Test-VendorManifest([string]$Root) {
    $path = Join-Path $Root 'upstream.json'
    if (!(Test-Path -LiteralPath $path -PathType Leaf)) {
        throw "Vendor manifest not found at $path. Run the sync first."
    }
    $manifest = Get-Content -Raw -Encoding UTF8 -LiteralPath $path | ConvertFrom-Json
    if (!$manifest.repo -or !$manifest.ref -or $manifest.commit -cnotmatch '^[0-9a-f]{40,64}$' -or
        !$manifest.commitDate -or !$manifest.syncedAt -or $manifest.license -cne 'MIT' -or !$manifest.sha256) {
        throw "Invalid upstream metadata in $path."
    }
    if (Compare-Object $syncedPaths @($manifest.syncedPaths) -CaseSensitive) {
        throw "syncedPaths in $path differ from the sync configuration."
    }
    if (Compare-Object $requiredMethods @($manifest.requiredMethods) -CaseSensitive) {
        throw "requiredMethods in $path differ from the sync configuration."
    }

    $actual = Get-VendorHashes $Root
    $expected = $manifest.sha256.PSObject.Properties
    $differences = Compare-Object @($expected.Name) @($actual.Keys) -CaseSensitive
    $changes = @(
        foreach ($difference in $differences) {
            if ($difference.SideIndicator -eq '=>') { "+ $($difference.InputObject) (unlisted file)" }
            else { "- $($difference.InputObject) (missing file)" }
        }
        foreach ($file in $expected) {
            if ($actual.Contains($file.Name) -and $file.Value -cne $actual[$file.Name]) {
                "~ $($file.Name) (SHA-256 mismatch)"
            }
        }
    )
    if ($changes.Count) { throw ("Vendor manifest mismatch:`n" + ($changes -join "`n")) }
    Write-Host "Vendor manifest OK: $($actual.Count) SHA-256 checksums at $($manifest.commit)."

    $portraits = Get-PortraitInventory $Root
    if ($manifest.portraits.count -ne $portraits.paths.Count -or
        $manifest.portraits.optimizedBytes -ne $portraits.bytes -or !$manifest.portraits.upstreamBytes) {
        throw 'Portrait count or size differs from the vendor manifest. Run the sync first.'
    }
    foreach ($folder in $portraitFolders) {
        if ($manifest.portraits.byDirectory.$folder -ne $portraits.counts[$folder]) {
            throw "Portrait count for assets/$folder differs from the vendor manifest."
        }
    }
    Write-Host "Portrait manifest OK: $($portraits.paths.Count) PNGs ($($portraits.bytes) bytes)."
    return $manifest
}

function Export-GitSnapshot([string]$Checkout, [string]$Revision, [string]$Destination, [string[]]$Paths) {
    $tree = Invoke-Git -C $Checkout -c core.quotePath=false ls-tree -r --full-tree $Revision -- @Paths
    foreach ($item in $tree) {
        if ($item -notmatch '^100(?:644|755) blob ([0-9a-f]+)\t(.+)$') {
            throw "Expected a regular upstream file, got $item."
        }
        $objectId = $Matches[1]
        $relativePath = $Matches[2]
        if ($relativePath -match '(^|/)__pycache__/|\.pyc$') { continue }

        # Stream the committed blob bytes directly, bypassing checkout line endings and filters.
        $path = Join-Path $Destination $relativePath
        [IO.Directory]::CreateDirectory((Split-Path -Parent $path)) | Out-Null
        $start = New-Object System.Diagnostics.ProcessStartInfo
        $start.FileName = $gitExe
        $start.WorkingDirectory = $Checkout
        $start.Arguments = "cat-file blob $objectId"
        $start.UseShellExecute = $false
        $start.RedirectStandardOutput = $true
        $start.CreateNoWindow = $true
        $process = [Diagnostics.Process]::Start($start)
        try {
            $stream = [IO.File]::Open($path, [IO.FileMode]::CreateNew)
            try { $process.StandardOutput.BaseStream.CopyTo($stream) }
            finally { $stream.Dispose() }
            $process.WaitForExit()
            if ($process.ExitCode -ne 0) { throw "Could not read upstream blob for $relativePath." }
        } finally { $process.Dispose() }
    }
    foreach ($path in $Paths) {
        if (!(Test-Path -LiteralPath (Join-Path $Destination $path))) {
            throw "Upstream commit $Revision is missing $path."
        }
    }
}

$hasSource = $LocalSource -or $PSBoundParameters.ContainsKey('RepoUrl') -or
    $PSBoundParameters.ContainsKey('Ref') -or $Commit
if ($CheckOnly) {
    Test-Protocol $vendor
    $installed = Test-VendorManifest $vendor
    if (!$hasSource) { return }
}

$tempName = 'ss-cafe-tracker-' + [Guid]::NewGuid().ToString('N')
$vendorParent = Split-Path -Parent $vendor
$tempRoot = if ($CheckOnly) { [IO.Path]::GetTempPath() } else { $vendorParent }
[IO.Directory]::CreateDirectory($tempRoot) | Out-Null
$tempRoot = [IO.Path]::GetFullPath((Join-Path $tempRoot '.'))
$temp = Join-Path $tempRoot $tempName
$stage = Join-Path $temp 'snapshot'
$backup = Join-Path $temp 'previous'
[IO.Directory]::CreateDirectory($stage) | Out-Null
$temp = (Resolve-Path -LiteralPath $temp).ProviderPath
if ((Split-Path -Parent $temp) -ne $tempRoot) {
    throw "Unexpected vendor staging directory: $temp."
}
$retainPrevious = $false
try {
    $selected = if ($Commit) { $Commit } else { $Ref }
    if ($LocalSource) {
        $checkout = (Resolve-Path -LiteralPath $LocalSource).ProviderPath
        $revision = Invoke-Git -C $checkout rev-parse --verify --end-of-options "${selected}^{commit}"
    } else {
        $checkout = Join-Path $temp 'source'
        Invoke-Git init --quiet $checkout
        Invoke-Git -C $checkout fetch --quiet --depth=1 -- $RepoUrl $selected
        $revision = Invoke-Git -C $checkout rev-parse --verify 'FETCH_HEAD^{commit}'
    }
    Export-GitSnapshot $checkout $revision $stage $syncedPaths
    Test-Protocol $stage
    if ((Get-Content -LiteralPath (Join-Path $stage 'LICENSE') -TotalCount 1 -Encoding UTF8) -cne 'MIT License') {
        throw "Upstream LICENSE at $revision no longer has the expected MIT license header."
    }
    $hashes = Get-VendorHashes $stage
    $portraitSource = Join-Path $temp 'portraits'
    Export-GitSnapshot $checkout $revision $portraitSource $portraitPaths
    $rawPortraits = Get-PortraitInventory $portraitSource

    if ($CheckOnly) {
        if ($installed.commit -cne $revision) {
            throw "Upstream commit differs: installed $($installed.commit), selected $revision."
        }
        $installedHashes = $installed.sha256.PSObject.Properties
        if ((Compare-Object @($installedHashes.Name) @($hashes.Keys) -CaseSensitive) -or
            @($installedHashes | Where-Object { $_.Value -cne $hashes[$_.Name] }).Count) {
            throw "Installed manifest differs from the selected upstream snapshot at $revision."
        }
        $installedPortraits = Get-PortraitInventory $vendor
        if ($installed.portraits.upstreamBytes -ne $rawPortraits.bytes -or
            (Compare-Object $installedPortraits.paths $rawPortraits.paths -CaseSensitive)) {
            throw "Installed portrait paths or upstream size differ from the selected snapshot at $revision."
        }
        Write-Host "Selected upstream snapshot matches the vendor manifest at $revision."
        return
    }

    $portraitPython = Join-Path $projectRoot '.venv-tracker/Scripts/python.exe'
    if (!(Test-Path -LiteralPath $portraitPython -PathType Leaf)) {
        throw 'Portrait optimization requires .venv-tracker with Pillow. See third_party/stellasora-tracker/README.md.'
    }
    & $portraitPython -I -B (Join-Path $PSScriptRoot 'optimize-tracker-assets.py') `
        (Join-Path $portraitSource 'assets') (Join-Path $stage 'assets')
    if ($LASTEXITCODE -ne 0) { throw "Portrait optimization failed (exit $LASTEXITCODE)." }
    $optimizedPortraits = Get-PortraitInventory $stage
    if (Compare-Object $rawPortraits.paths $optimizedPortraits.paths -CaseSensitive) {
        throw 'Optimized portrait paths differ from upstream.'
    }

    if (Test-Path -LiteralPath $vendor) {
        Get-ChildItem -LiteralPath $vendor -Force |
            Where-Object { $_.Name -notin @('stellasora_toolkit', 'LICENSE', 'pyproject.toml', 'docs', 'upstream.json', 'assets') } |
            Copy-Item -Destination $stage -Recurse -Force
        $vendorDocs = Join-Path $vendor 'docs'
        if (Test-Path -LiteralPath $vendorDocs) {
            Get-ChildItem -LiteralPath $vendorDocs -Force | Where-Object Name -ne 'electron-protocol.json' |
                Copy-Item -Destination (Join-Path $stage 'docs') -Recurse -Force
        }
    }
    $manifest = [ordered]@{
        repo = $RepoUrl
        ref = $Ref
        commit = $revision
        commitDate = (Invoke-Git -C $checkout show -s --format=%cI $revision)
        syncedAt = [DateTimeOffset]::UtcNow.ToString('o')
        license = 'MIT'
        syncedPaths = $syncedPaths
        requiredMethods = $requiredMethods
        sha256 = $hashes
        portraits = [ordered]@{
            count = $optimizedPortraits.paths.Count
            upstreamBytes = $rawPortraits.bytes
            optimizedBytes = $optimizedPortraits.bytes
            byDirectory = $optimizedPortraits.counts
        }
    }
    [IO.File]::WriteAllText((Join-Path $stage 'upstream.json'), ($manifest | ConvertTo-Json -Depth 5) + "`n")

    # Publish the staged snapshot on the same volume, restoring the old directory on failure.
    if (Test-Path -LiteralPath $vendor) { [IO.Directory]::Move($vendor, $backup) }
    try { [IO.Directory]::Move($stage, $vendor) }
    catch {
        if (Test-Path -LiteralPath $backup) {
            $retainPrevious = $true
            [IO.Directory]::Move($backup, $vendor)
            $retainPrevious = $false
        }
        throw
    }
    Write-Host "Synced $($hashes.Count) files from $revision."
    Write-Host "Synced $($optimizedPortraits.paths.Count) portraits: $($rawPortraits.bytes) -> $($optimizedPortraits.bytes) bytes."
} finally {
    if ($retainPrevious) {
        Write-Warning "Previous vendor snapshot retained at $backup."
    } else {
        Remove-Item -LiteralPath $temp -Recurse -Force
    }
}
