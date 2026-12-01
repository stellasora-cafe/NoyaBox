#Requires -Version 5.1
[CmdletBinding()]
param(
    [string]$PythonExe,
    [string]$VenvDir = '.venv-tracker',
    [string]$OutputDir = 'build\engine',
    [bool]$OneFile = $true
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false
$projectRoot = Split-Path -Parent $PSScriptRoot
$vendor = Join-Path $projectRoot 'third_party/stellasora-tracker'
$entry = Join-Path $vendor 'engine_entry.py'
$assets = Join-Path $vendor 'assets'

function Resolve-ProjectPath([string]$Path) {
    if (![IO.Path]::IsPathRooted($Path)) { $Path = Join-Path $projectRoot $Path }
    [IO.Path]::GetFullPath($Path)
}

function Get-PythonInfo([string]$Executable) {
    $probe = 'import json, sys; print(json.dumps(dict(version=list(sys.version_info[:3]), release=sys.version_info.releaselevel, implementation=sys.implementation.name, base=sys.base_prefix)))'
    $result = & $Executable -I -B -c $probe 2>$null
    if ($LASTEXITCODE -ne 0) { return }
    $info = $result | ConvertFrom-Json
    $version = [version]($info.version -join '.')
    [pscustomobject]@{
        Exe = $Executable
        Version = $version
        Release = $info.release
        Base = $info.base
        Compatible = $info.implementation -eq 'cpython' -and $info.release -eq 'final' -and
            $version.Major -eq 3 -and $version.Minor -ge 10 -and $version.Minor -le 14
    }
}

$venvPath = Resolve-ProjectPath $VenvDir
$outputPath = Resolve-ProjectPath $OutputDir
$venvPython = Join-Path $venvPath 'Scripts\python.exe'
$venvInfo = if (Test-Path -LiteralPath $venvPython -PathType Leaf) { Get-PythonInfo $venvPython }
if ($PythonExe) {
    $command = Get-Command $PythonExe -CommandType Application | Select-Object -First 1
    $selected = Get-PythonInfo $command.Source
    if (!$selected -or !$selected.Compatible) {
        $detected = if ($selected) { "$($selected.Version) $($selected.Release)" } else { 'version probe failed' }
        throw "Python '$PythonExe' ($detected) is incompatible. Use a stable CPython 3.10 through 3.14."
    }
    if ($venvInfo -and $venvInfo.Base -ne $selected.Base) {
        throw "The environment at $venvPath uses $($venvInfo.Base). Choose a different -VenvDir for $PythonExe."
    }
} elseif ($venvInfo.Compatible) {
    $selected = $venvInfo
} else {
    $launcher = Get-Command py -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    $candidates = @(
        if ($launcher) {
            & $launcher.Source -0p | ForEach-Object {
                if ($_ -match '((?:[A-Za-z]:\\|\\\\).+\.exe)\s*$') { $Matches[1] }
            }
        }
        Get-Command python -All -CommandType Application -ErrorAction SilentlyContinue |
            Where-Object { $_.Source -notmatch '[/\\]Microsoft[/\\]WindowsApps[/\\]python\.exe$' } |
            ForEach-Object { $_.Source }
    )
    $detected = @($candidates | Select-Object -Unique | ForEach-Object { Get-PythonInfo $_ })
    $selected = $detected | Where-Object Compatible | Sort-Object Version -Descending | Select-Object -First 1
    if (!$selected) {
        $versions = ($detected | ForEach-Object { "$($_.Version) $($_.Release) ($($_.Exe))" }) -join ', '
        if (!$versions) { $versions = 'no usable interpreter on py -0p or PATH' }
        throw "A stable CPython 3.10 through 3.14 is required for Pillow and PyInstaller. Detected: $versions. Use -PythonExe to select a compatible installation."
    }
}

if ((Test-Path -LiteralPath $venvPath) -and !$venvInfo.Compatible) {
    throw "The environment at $venvPath is incomplete or incompatible. Choose a different -VenvDir."
}

if (!(Test-Path -LiteralPath (Join-Path $vendor 'stellasora_toolkit/desktop_engine.py') -PathType Leaf)) {
    throw 'Vendored engine source is missing. Run sync-tracker-upstream.ps1 first.'
}
if (!(Test-Path -LiteralPath $assets -PathType Container)) {
    throw 'Vendored portraits are missing. Run sync-tracker-upstream.ps1 first.'
}
Write-Host "Using CPython $($selected.Version) ($($selected.Exe))."
if (!$venvInfo) {
    & $selected.Exe -m venv $venvPath
    if ($LASTEXITCODE -ne 0) { throw "Creating the Python environment at $venvPath failed (exit $LASTEXITCODE)." }
}
& $venvPython -m pip install --disable-pip-version-check '--only-binary=:all:' 'Pillow>=10' 'PyInstaller>=6'
if ($LASTEXITCODE -ne 0) { throw "Installing Pillow and PyInstaller wheels failed (exit $LASTEXITCODE)." }

$outputParent = Split-Path -Parent $outputPath
$work = Join-Path $outputParent ('ss-cafe-engine-' + [Guid]::NewGuid().ToString('N'))
$dist = Join-Path $work 'dist'
[IO.Directory]::CreateDirectory($work) | Out-Null
$work = (Resolve-Path -LiteralPath $work).ProviderPath
if ((Split-Path -Parent $work) -ne $outputParent) { throw "Unexpected build staging directory: $work." }
$stagedPrevious = Join-Path $work 'previous'
$retainPrevious = $false
try {
    # build_electron.ps1 uses a console entry point with no hidden imports or collection flags.
    $mode = if ($OneFile) { '--onefile' } else { '--onedir' }
    $arguments = @(
        '--noconfirm', '--clean', '--console', $mode, '--name', 'StellaSoraEngine',
        '--distpath', $dist, '--workpath', (Join-Path $work 'work'), '--specpath', $work
    )
    foreach ($module in @('PySide6', 'PyQt6', 'tkinter', 'unittest', 'test', 'pydoc', 'matplotlib')) {
        $arguments += @('--exclude-module', $module)
    }
    $originalPath = $env:PATH
    $originalBytecode = $env:PYTHONDONTWRITEBYTECODE
    try {
        $env:PATH = @((Split-Path -Parent $venvPython), (Join-Path $env:SystemRoot 'System32'), $env:SystemRoot) -join ';'
        $env:PYTHONDONTWRITEBYTECODE = '1'
        & $venvPython -m PyInstaller @arguments $entry
        if ($LASTEXITCODE -ne 0) { throw "PyInstaller failed (exit $LASTEXITCODE)." }
    } finally {
        $env:PATH = $originalPath
        $env:PYTHONDONTWRITEBYTECODE = $originalBytecode
    }

    $artifactName = if ($OneFile) { 'StellaSoraEngine.exe' } else { 'StellaSoraEngine' }
    $stagedArtifact = Join-Path $dist $artifactName
    $stagedAssets = Join-Path $dist 'assets'
    Copy-Item -LiteralPath $assets -Destination $stagedAssets -Recurse
    $executable = if ($OneFile) { $stagedArtifact } else { Join-Path $stagedArtifact 'StellaSoraEngine.exe' }
    $smokeApp = Join-Path $work 'smoke-app'
    $smokeData = Join-Path $work 'smoke-data'
    [IO.Directory]::CreateDirectory($smokeApp) | Out-Null
    $start = New-Object System.Diagnostics.ProcessStartInfo
    $start.FileName = $executable
    $start.Arguments = "--offline --output `"$smokeData`" --app-root `"$smokeApp`" --assets `"$stagedAssets`""
    $start.WorkingDirectory = $work
    $start.UseShellExecute = $false
    $start.CreateNoWindow = $true
    $start.RedirectStandardInput = $true
    $start.RedirectStandardOutput = $true
    $start.RedirectStandardError = $true
    $start.StandardOutputEncoding = [Text.Encoding]::UTF8
    $start.StandardErrorEncoding = [Text.Encoding]::UTF8
    $process = [Diagnostics.Process]::Start($start)
    try {
        $stdout = $process.StandardOutput.ReadToEndAsync()
        $stderr = $process.StandardError.ReadToEndAsync()
        $process.StandardInput.WriteLine('{"id":1,"method":"app.state"}')
        $process.StandardInput.WriteLine('{"id":2,"method":"app.shutdown"}')
        $process.StandardInput.Close()
        if (!$process.WaitForExit(60000)) {
            & taskkill.exe /PID $process.Id /T /F | Out-Null
            throw 'The offline smoke test timed out after 60 seconds.'
        }
        if ($process.ExitCode -ne 0) {
            throw "Engine smoke test failed (exit $($process.ExitCode)). $($stderr.GetAwaiter().GetResult())"
        }
        $responses = $stdout.GetAwaiter().GetResult()
    } finally {
        $process.Dispose()
    }
    $messages = @($responses -split '\r?\n' | Where-Object { $_ } | ForEach-Object { $_ | ConvertFrom-Json })
    if ($messages.Count -ne 3 -or $messages[0].type -cne 'event' -or $messages[0].name -cne 'ready' -or
        $messages[0].payload.protocolVersion -ne 1 -or $messages[1].id -ne 1 -or
        $messages[1].result.packaged -ne $true -or $messages[2].id -ne 2 -or $messages[2].result.ok -ne $true) {
        throw "Unexpected offline engine response: $responses"
    }
    Write-Host 'Offline smoke test OK: ready (protocol 1), app.state, app.shutdown.'
    $size = (Get-Item -LiteralPath $executable).Length

    [IO.Directory]::CreateDirectory($outputPath) | Out-Null
    $destination = Join-Path $outputPath $artifactName
    $artifactNames = @($artifactName, 'assets')
    $published = @()
    [IO.Directory]::CreateDirectory($stagedPrevious) | Out-Null
    try {
        foreach ($name in $artifactNames) {
            $target = Join-Path $outputPath $name
            if (Test-Path -LiteralPath $target) {
                Move-Item -LiteralPath $target -Destination (Join-Path $stagedPrevious $name)
            }
        }
        foreach ($name in $artifactNames) {
            Move-Item -LiteralPath (Join-Path $dist $name) -Destination (Join-Path $outputPath $name)
            $published += $name
        }
    } catch {
        $retainPrevious = $true
        foreach ($name in $published) {
            Move-Item -LiteralPath (Join-Path $outputPath $name) -Destination (Join-Path $dist $name)
        }
        foreach ($name in $artifactNames) {
            $previous = Join-Path $stagedPrevious $name
            if (Test-Path -LiteralPath $previous) {
                Move-Item -LiteralPath $previous -Destination (Join-Path $outputPath $name)
            }
        }
        $retainPrevious = $false
        throw
    }
    $result = if ($OneFile) { $destination } else { Join-Path $destination 'StellaSoraEngine.exe' }
    Write-Host "Built $result ($size bytes) with portraits in $(Join-Path $outputPath 'assets')."
} finally {
    if ($retainPrevious) {
        Write-Warning "Previous engine retained at $stagedPrevious."
    } else {
        try { Remove-Item -LiteralPath $work -Recurse -Force }
        catch { Write-Warning "Could not remove build staging directory '$work': $($_.Exception.Message)" }
    }
}
