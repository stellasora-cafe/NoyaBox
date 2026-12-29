#Requires -Version 7.0
# Only executes GUID-scoped installers with a text file in place of the launcher.
[CmdletBinding()]
param([string] $MakeNSIS)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
if (-not $IsWindows) { throw '请在 Windows 上使用 PowerShell 7。' }
$id = [guid]::NewGuid()
$repo = (Resolve-Path "$PSScriptRoot/../..").Path
$root = Join-Path $repo "build/installer-smoke/$id"
$dir = Join-Path $root '安装 目录'
$file = Join-Path $dir 'NoyaBox.exe'
$uninstall = Join-Path $dir 'Uninstall.exe'
$desktop = Join-Path $root 'Desktop/尘沙工具箱.lnk'
$menu = Join-Path $root 'Programs/尘沙工具箱.lnk'
$key = "Software\NoyaBoxInstallerTests\$id"
$hive = [Microsoft.Win32.RegistryKey]::OpenBaseKey('CurrentUser', 'Registry64')
Write-Host "隔离测试目录 $root"

function Assert-SetupState([bool]$Condition, [string]$Reason) {
    if (-not $Condition) { throw $Reason }
}

function New-TestSetup([string]$Tag) {
    [IO.File]::WriteAllText((Join-Path $root 'fixture.bin'), "text fixture $Tag")
    & "$PSScriptRoot/build.ps1" -SmokeId $id -Version $Tag -MakeNSIS $MakeNSIS
    $info = [Diagnostics.FileVersionInfo]::GetVersionInfo((Join-Path $root "NoyaBox-Setup-$Tag.exe"))
    $expected = if ($Tag -eq 'preview') { '0.0.0.0' } else { $Tag.Substring(1) + '.0' }
    Assert-SetupState ($info.FileVersion -eq $expected -and $info.ProductVersion -eq $expected) 'PE 版本号不符。'
    Assert-SetupState ($info.CompanyName -eq '星塔咖啡厅' -and $info.FileDescription -eq '尘沙工具箱安装程序') 'PE 中文信息不符。'
    Assert-SetupState ($info.OriginalFilename -eq "NoyaBox-Setup-$Tag.exe") 'PE 原始文件名不符。'
}

function Invoke-TestSetup([string]$Path, [int]$Code = 0) {
    Assert-SetupState ([IO.File]::Exists($Path) -and [IO.Path]::GetFullPath($Path).StartsWith("$root\")) '测试程序位置错误。'
    $process = Start-Process -FilePath $Path -WorkingDirectory $root -ArgumentList '/S' -WindowStyle Hidden -Wait -PassThru
    Assert-SetupState ($process.ExitCode -eq $Code) "$Path 预期返回 $Code，实际返回 $($process.ExitCode)。"
}

function Assert-Installation([string]$Tag) {
    Assert-SetupState ([IO.File]::ReadAllText($file) -eq "text fixture $Tag") '主文件内容不符。'
    Assert-SetupState ([IO.File]::Exists($uninstall)) '缺少卸载器。'
    $registration = $hive.OpenSubKey($key)
    Assert-SetupState ($null -ne $registration) '未写入 64 位测试注册表。'
    try {
        Assert-SetupState ($registration.GetValue('InstallLocation') -eq $dir) '安装路径不符。'
        Assert-SetupState ($registration.GetValue('DisplayVersion') -eq $Tag) '版本不符。'
        Assert-SetupState ($registration.GetValue('UninstallString') -eq ('"' + $uninstall + '"')) '卸载命令不符。'
        Assert-SetupState ($registration.GetValue('QuietUninstallString') -eq ('"' + $uninstall + '" /S')) '静默卸载命令不符。'
    } finally { $registration.Dispose() }
    # The legacy WScript accessor can return an ANSI or short path for Unicode folders.
    $shell = New-Object -ComObject Shell.Application
    foreach ($link in @($desktop, $menu)) {
        Assert-SetupState ([IO.File]::Exists($link)) "缺少快捷方式 $link。"
        $folder = $shell.NameSpace([IO.Path]::GetDirectoryName($link))
        $shortcut = $folder.ParseName([IO.Path]::GetFileName($link)).GetLink
        $legacy = (New-Object -ComObject WScript.Shell).CreateShortcut($link)
        Write-Host "测试快捷方式 $link → $($shortcut.Path)（WScript 读取值 $($legacy.TargetPath)）"
        Assert-SetupState ($shortcut.Path -eq $file -and !$shortcut.Arguments) "快捷方式目标不符，预期 $file，实际 $($shortcut.Path)，参数 $($shortcut.Arguments)。"
    }
}

$tempBefore = $env:TEMP
$tmpBefore = $env:TMP
$appDataBefore = $env:APPDATA
try {
    Assert-SetupState (-not [IO.Directory]::Exists($root) -and $null -eq $hive.OpenSubKey($key)) '测试 ID 已存在。'
    $env:TEMP = $env:TMP = [IO.Directory]::CreateDirectory((Join-Path $root 'temp')).FullName
    New-TestSetup 'preview'
    New-TestSetup 'v1.0.0'
    New-TestSetup 'v1.0.1'
    Write-Host '预览版和正式版安装程序的 PE 版本信息通过'
    $first = Join-Path $root 'NoyaBox-Setup-v1.0.0.exe'
    $next = Join-Path $root 'NoyaBox-Setup-v1.0.1.exe'

    $protected = @(
        (Join-Path $dir 'tracker/accounts.json')
        (Join-Path $dir 'jploc-backups/original.bin')
        (Join-Path $dir 'user-note.txt')
        (Join-Path $root 'AppData/ss-cafe-tool/tracker/legacy.json')
        (Join-Path $root 'AppData/noyabox/tracker/current.json')
        (Join-Path $root 'AppData/noyabox/camp/authorization.dat')
    )
    foreach ($path in $protected) {
        [void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($path))
        [IO.File]::WriteAllText($path, "keep $id")
    }
    $env:APPDATA = Join-Path $root 'AppData'
    Invoke-TestSetup $first
    Assert-Installation 'v1.0.0'
    Write-Host '首次安装与快捷方式通过'
    $lock = [IO.File]::Open($file, 'Open', 'Read', 'Read')
    try {
        Invoke-TestSetup $next 32
        # NSIS uninstalls via a child in TEMP. The parent reports a successful
        # hand-off, so check that the actual installation survived below.
        Invoke-TestSetup $uninstall
    } finally { $lock.Dispose() }
    Assert-Installation 'v1.0.0'
    Write-Host '占用期间拒绝升级和卸载，原文件完好'
    Invoke-TestSetup $next
    Assert-Installation 'v1.0.1'
    Write-Host '原地升级通过'
    Invoke-TestSetup $uninstall
    foreach ($path in @($desktop, $menu, $file, $uninstall)) {
        Assert-SetupState (-not [IO.File]::Exists($path)) "卸载后仍有 $path。"
    }
    Assert-SetupState ($null -eq $hive.OpenSubKey($key)) '卸载后测试注册表项未移除。'
    foreach ($path in $protected) {
        Assert-SetupState ([IO.File]::ReadAllText($path) -eq "keep $id") "应保留的文件被修改 $path。"
    }
    Write-Host '卸载、保留其他文件及新旧档案通过'

    [IO.File]::WriteAllText($file, 'portable')
    Invoke-TestSetup $first 80
    Assert-SetupState ([IO.File]::ReadAllText($file) -eq 'portable') '已有同名主程序被覆盖。'
    [IO.File]::Delete($file)
    [IO.File]::WriteAllText($desktop, 'unowned')
    Invoke-TestSetup $first
    Invoke-TestSetup $uninstall
    Assert-SetupState ([IO.File]::ReadAllText($desktop) -eq 'unowned') '已有同名桌面快捷方式被影响。'
    Assert-SetupState ($null -eq $hive.OpenSubKey($key)) '测试注册表清理失败。'
    Write-Host '同名外部文件保护通过'
} finally {
    $env:TEMP = $tempBefore
    $env:TMP = $tmpBefore
    $env:APPDATA = $appDataBefore
    $hive.Dispose()
}
