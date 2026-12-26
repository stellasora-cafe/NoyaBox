#Requires -Version 7.0
[CmdletBinding()]
param([scriptblock]$Scenario, [switch]$Light)
$ErrorActionPreference = 'Stop'
Push-Location (Split-Path $PSScriptRoot)
$id = 'noyabox-' + [guid]::NewGuid().ToString('N').Substring(0,12)
$run = Join-Path $PWD "build/$id"
$socket = Join-Path ([IO.Path]::GetTempPath()) "$id.sock"
$previousSocket = $env:MYGO_AUTOMATION
$previousTheme = $env:SS_CAFE_UI_THEME
$previousBackground = $env:MYGO_DEV_BACKGROUND
$previousCGO = $env:CGO_ENABLED
$connected = $false
$app = $null

function Invoke-MyGoUI {
    go tool mygo-automation @args --session $id
    if ($LASTEXITCODE) { throw "mygo-automation $args failed ($LASTEXITCODE)" }
}
function Save-MyGoScreen([string]$Name) {
    if ($Name -in 'launcher','jp') {
        $wallpaper = if ($Name -eq 'jp') { 'stella-background-jp' } else { 'stella-background' }
        $until = [datetime]::UtcNow.AddSeconds(12)
        while (!(Test-Path -LiteralPath "$run/$wallpaper") -and !$app.HasExited -and [datetime]::UtcNow -lt $until) {
            Start-Sleep -Milliseconds 100
        }
        if (!(Test-Path -LiteralPath "$run/$wallpaper")) { Write-Warning "Wallpaper unavailable for $Name" }
        try { Invoke-MyGoUI wait key=event --timeout 6s --settle | Out-Null }
        catch { Write-Warning "Online banner unavailable for $Name" }
    }
    Invoke-MyGoUI snapshot --full | Set-Content "$run/$Name.txt"
    Invoke-MyGoUI screenshot "$run/$Name.png"
}
function Invoke-MyGoButton([string]$Selector) {
    Invoke-MyGoUI press $Selector --settle --timeout 2s | Out-Null
}
try {
    $null = New-Item -Type Directory -Path $run
    Write-Host "UI artifacts $run"
    $env:CGO_ENABLED = '0'
    $exe = "$run/noyabox-dev-build.exe"
    # MyGo keys its single-instance lock by app name and package identifier, independently of the data directory.
    go build -tags 'devbuild,mygo_automation' -trimpath -ldflags="-s -w -H=windowsgui -linkmode=internal -X github.com/egoist/mygo.packageIdentifier=cafe.stellasora.noyabox.$id" -o $exe ./cmd/noyabox
    if ($LASTEXITCODE) { throw 'devbuild failed' }
    foreach ($entry in @{'stella-install-path'='cn'; 'stella-install-path-jp'='jp'}.GetEnumerator()) {
        $folder = New-Item -ItemType Directory -Path "$run/$($entry.Value)"
        Set-Content -LiteralPath "$run/$($entry.Key)" -NoNewline -Encoding utf8NoBOM -Value $folder.FullName
    }
    $env:SS_CAFE_UI_THEME = $(if ($Light) { 'light' } else { 'dark' })
    $env:MYGO_DEV_BACKGROUND = '1'
    $env:MYGO_AUTOMATION = $socket
    $app = Start-Process -FilePath $exe -WorkingDirectory $run -PassThru -WindowStyle Hidden -RedirectStandardError "$run/stderr.log"
    $env:MYGO_AUTOMATION = $previousSocket
    $env:MYGO_DEV_BACKGROUND = $previousBackground
    $env:SS_CAFE_UI_THEME = $previousTheme
    $deadline = [datetime]::UtcNow.AddSeconds(25)
    while (!(Test-Path -LiteralPath $socket)) {
        if ($app.HasExited -or [datetime]::UtcNow -gt $deadline) {
            Get-Content "$run/stderr.log"
            throw 'MyGo automation socket unavailable'
        }
        Start-Sleep -Milliseconds 100
    }
    Invoke-MyGoUI open --socket $socket
    $connected = $true
    Invoke-MyGoUI wait key=settings --settle --timeout 2s | Out-Null
    Save-MyGoScreen launcher
    if ($Scenario) { & $Scenario }
    else {
        Invoke-MyGoButton key=settings
        Save-MyGoScreen settings
        Invoke-MyGoButton key=diagnostics
        Save-MyGoScreen diagnostics
        Invoke-MyGoButton key=back
        Invoke-MyGoButton key=dismiss
        Invoke-MyGoButton key=jp
        Save-MyGoScreen jp
        Invoke-MyGoButton key=region-patch
        Save-MyGoScreen localization
        Invoke-MyGoButton key=back
        Invoke-MyGoButton key=cn
        Invoke-MyGoButton key=tools
        Invoke-MyGoUI wait --text '卡池保底' --settle | Out-Null
        Save-MyGoScreen tracker
        Invoke-MyGoUI wheel 760 480 0 240 --settle | Out-Null
        Save-MyGoScreen tracker-scroll
        Invoke-MyGoButton 'key=nav-招募记录'
        Save-MyGoScreen records
        Invoke-MyGoButton 'key=nav-旅人角色'
        Save-MyGoScreen roster
        Invoke-MyGoButton 'key=nav-好感度'
        Save-MyGoScreen affinity
        Invoke-MyGoButton 'key=nav-活动日历'
        Save-MyGoScreen calendar
        Invoke-MyGoButton 'key=nav-数据管理'
        Save-MyGoScreen data
        Invoke-MyGoButton 'key=nav-账号与设置'
        Invoke-MyGoButton key=new-account
        Invoke-MyGoUI fill key=account-name 'UI 验证' --settle | Out-Null
        Save-MyGoScreen account
        if (!(Select-String -Quiet -LiteralPath "$run/account.txt" -SimpleMatch 'value="UI 验证"')) {
            throw 'Account name input was lost'
        }
        Invoke-MyGoUI key Escape --settle | Out-Null
        Invoke-MyGoButton key=back
    }
} finally {
    $env:MYGO_AUTOMATION = $previousSocket
    $env:MYGO_DEV_BACKGROUND = $previousBackground
    $env:SS_CAFE_UI_THEME = $previousTheme
    $env:CGO_ENABLED = $previousCGO
    if ($connected) {
        try { Invoke-MyGoUI close } catch { Write-Warning $_ }
    }
    if ($app -and !$app.HasExited) {
        $null = $app.CloseMainWindow()
        if (!$app.WaitForExit(5000)) { $app.Kill(); $app.WaitForExit() }
    }
    if (Test-Path -LiteralPath $socket) { Remove-Item -LiteralPath $socket -Force }
    Pop-Location
}
