#Requires -Version 7.0
# Build with NSIS 3 on Windows. No network tools or downloaded plugins required.
[CmdletBinding(DefaultParameterSetName = 'Setup')]
param(
    [ValidatePattern('^(preview|v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*))$')]
    [string] $Version = 'preview',
    [string] $MakeNSIS,
    [Parameter(ParameterSetName = 'Setup')]
    [string] $DiagnosticsOrigin = '',
    [Parameter(ParameterSetName = 'Setup')]
    [string] $DiagnosticsDisclosure = '',
    [Parameter(Mandatory, ParameterSetName = 'Artwork')]
    [switch] $AssetsOnly,
    [Parameter(Mandatory, ParameterSetName = 'Smoke')]
    [guid] $SmokeId
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
if (-not $IsWindows) { throw '请在 Windows 上使用 PowerShell 7。' }
$repo = (Resolve-Path "$PSScriptRoot/../..").Path
$build = Join-Path $repo 'build'
$smoke = $PSCmdlet.ParameterSetName -eq 'Smoke'
if ($smoke) {
    if ($SmokeId -eq [guid]::Empty) { throw '测试 ID 不能为空。' }
    $build = Join-Path $build "installer-smoke/$SmokeId"
}
$assets = Join-Path $build 'installer'
[void][IO.Directory]::CreateDirectory($assets)

function New-BrandedBitmap([int]$Width, [int]$Height, [int]$Size, [int]$X, [int]$Y) {
    $canvas = [Drawing.Bitmap]::new($Width, $Height, [Drawing.Imaging.PixelFormat]::Format24bppRgb)
    $graphics = [Drawing.Graphics]::FromImage($canvas)
    try {
        $graphics.SmoothingMode = 'AntiAlias'
        $graphics.InterpolationMode = 'HighQualityBicubic'
        $graphics.PixelOffsetMode = 'HighQuality'
        $graphics.Clear([Drawing.Color]::White)
        if ($Height -gt 100) {
            $gradient = [Drawing.Drawing2D.LinearGradientBrush]::new(
                [Drawing.Rectangle]::new(0, 0, $Width, $Height),
                [Drawing.Color]::FromArgb(255, 241, 237),
                [Drawing.Color]::FromArgb(225, 240, 254), [single]75)
            try { $graphics.FillRectangle($gradient, 0, 0, $Width, $Height) }
            finally { $gradient.Dispose() }
            $graphics.FillEllipse([Drawing.Brushes]::White, 7, 79, 150, 150)
            foreach ($point in @(@(35, 53, 7), @(123, 248, 9), @(18, 237, 5), @(136, 74, 4))) {
                $a, $b, $s = $point
                $points = [Drawing.Point[]]@(
                    [Drawing.Point]::new($a, $b - $s), [Drawing.Point]::new($a + 2, $b - 2),
                    [Drawing.Point]::new($a + $s, $b), [Drawing.Point]::new($a + 2, $b + 2),
                    [Drawing.Point]::new($a, $b + $s), [Drawing.Point]::new($a - 2, $b + 2),
                    [Drawing.Point]::new($a - $s, $b), [Drawing.Point]::new($a - 2, $b - 2)
                )
                $graphics.FillPolygon([Drawing.Brushes]::White, $points)
            }
        }
        $graphics.DrawImage($logo, $X, $Y, $Size, $Size)
    } finally { $graphics.Dispose() }
    return $canvas
}

function New-InstallerIcon([string]$Destination) {
    # NSIS needs classic DIB entries for small sizes. Windows uses the 256px PNG on high DPI.
    $sizes = 16, 24, 32, 48, 64, 128, 256
    $writer = [IO.BinaryWriter]::new([IO.File]::Create($Destination))
    try {
        $writer.Write([uint16]0)
        $writer.Write([uint16]1)
        $writer.Write([uint16]$sizes.Count)
        $offset = 6 + 16 * $sizes.Count
        foreach ($size in $sizes) {
            $image = [Drawing.Bitmap]::new($size, $size, [Drawing.Imaging.PixelFormat]::Format32bppArgb)
            $gfx = [Drawing.Graphics]::FromImage($image)
            $part = [IO.BinaryWriter]::new([IO.MemoryStream]::new())
            try {
                $gfx.InterpolationMode = 'HighQualityBicubic'
                $gfx.PixelOffsetMode = 'HighQuality'
                $gfx.DrawImage($logo, 0, 0, $size, $size)
                if ($size -eq 256) {
                    $image.Save($part.BaseStream, [Drawing.Imaging.ImageFormat]::Png)
                } else {
                    $row = $size * 4
                    $mask = [byte[]]::new(4 * [math]::Ceiling($size / 32) * $size)
                    foreach ($field in @(40, $size, ($size * 2), 0x200001, 0, ($size * $row), 0, 0, 0, 0)) {
                        $part.Write([int]$field)
                    }
                    $image.RotateFlip([Drawing.RotateFlipType]::RotateNoneFlipY)
                    $pixels = $image.LockBits([Drawing.Rectangle]::new(0, 0, $size, $size),
                        [Drawing.Imaging.ImageLockMode]::ReadOnly, $image.PixelFormat)
                    try {
                        $data = [byte[]]::new($row * $size)
                        [Runtime.InteropServices.Marshal]::Copy($pixels.Scan0, $data, 0, $data.Length)
                        $part.Write($data)
                    } finally { $image.UnlockBits($pixels) }
                    $part.Write($mask)
                }
                $bytes = $part.BaseStream.ToArray()
                $writer.Write([byte]($size % 256))
                $writer.Write([byte]($size % 256))
                $writer.Write([uint16]0)
                $writer.Write([uint16]1)
                $writer.Write([uint16]32)
                $writer.Write([int]$bytes.Length)
                $writer.Write([int]$offset)
                $next = $writer.BaseStream.Position
                $writer.BaseStream.Position = $offset
                $writer.Write($bytes)
                $writer.BaseStream.Position = $next
                $offset += $bytes.Length
            } finally { $part.Dispose(); $gfx.Dispose(); $image.Dispose() }
        }
    } finally { $writer.Dispose() }
}

Add-Type -AssemblyName System.Drawing
$logo = [Drawing.Image]::FromFile((Join-Path $repo 'toolbox/noyabox.png'))
try {
    New-InstallerIcon (Join-Path $assets 'NoyaBox.ico')
    $sidebar = New-BrandedBitmap 164 314 138 13 85
    try { $sidebar.Save((Join-Path $assets 'side.bmp'), [Drawing.Imaging.ImageFormat]::Bmp) }
    finally { $sidebar.Dispose() }
    $header = New-BrandedBitmap 150 57 49 89 4
    try { $header.Save((Join-Path $assets 'header.bmp'), [Drawing.Imaging.ImageFormat]::Bmp) }
    finally { $header.Dispose() }
} finally { $logo.Dispose() }
if ($AssetsOnly) { return }

if (-not $MakeNSIS) {
    $candidates = @(
        (Get-Command makensis.exe -ErrorAction SilentlyContinue | ForEach-Object Source)
        "${env:ProgramFiles(x86)}\NSIS\makensis.exe"
        "$env:ProgramFiles\NSIS\makensis.exe"
        (Get-ChildItem "$env:LOCALAPPDATA/electron-builder/Cache/nsis-3.*/*/makensis.exe" -File -ErrorAction SilentlyContinue |
            Sort-Object FullName -Descending | ForEach-Object FullName)
    )
    $MakeNSIS = $candidates | Where-Object { Test-Path -LiteralPath $_ -PathType Leaf } | Select-Object -First 1
}
if (-not $MakeNSIS) { throw '未找到 NSIS 3。请通过 -MakeNSIS 指定 makensis.exe。' }

$target = Join-Path $build "NoyaBox-Setup-$Version.exe"
$payload = Join-Path $build "NoyaBox-$Version.exe"
$fileVersion = if ($Version -eq 'preview') { '0.0.0.0' } else { $Version.TrimStart('v') + '.0' }
$options = @('/V2', '/INPUTCHARSET', 'UTF8', "/DASSETS=$assets", "/DOUTPUT=$target",
    "/DVERSION=$Version", "/DFILEVERSION=$fileVersion")
if ($smoke) {
    $payload = Join-Path $build 'fixture.bin'
    $options += @("/DSMOKE_ID=$SmokeId", "/DSMOKE_ROOT=$build")
} else {
    & "$repo/tools/build-windows.ps1" -Version $Version -OutFile $payload `
        -DiagnosticsOrigin $DiagnosticsOrigin -DiagnosticsDisclosure $DiagnosticsDisclosure
    if ($LASTEXITCODE -ne 0) { throw '构建尘沙工具箱失败。' }
}
if (-not [IO.File]::Exists($payload)) { throw "缺少安装载荷 $payload" }
& $MakeNSIS @options "/DPAYLOAD=$payload" (Join-Path $PSScriptRoot 'NoyaBox.nsi')
if ($LASTEXITCODE -ne 0 -or -not [IO.File]::Exists($target)) { throw '构建安装程序失败。' }
Write-Host "已生成 $target"
