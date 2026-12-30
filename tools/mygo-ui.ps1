#Requires -Version 7.0
[CmdletBinding()]
param([scriptblock]$Scenario, [switch]$Light, [switch]$Compact, [switch]$TrayOnly, [switch]$DiagnosticOffer, [switch]$UpgradeFromV100, [switch]$UpgradeFromV101,
    [ValidateSet('Manual','Automatic','Decline')][string]$CrashRecovery,
    [ValidateSet('Copy','Fresh')][string]$Migration,
    [ValidateSet('Empty','Single','Pair','All','PausedJP')][string]$Installed = 'Pair')
$ErrorActionPreference = 'Stop'
Push-Location (Split-Path $PSScriptRoot)
$id = 'noyabox-' + [guid]::NewGuid().ToString('N').Substring(0,12)
$run = Join-Path $PWD "build/$id"
if ($UpgradeFromV100 -and $UpgradeFromV101) { throw 'Select one prior version' }
$upgrade = $UpgradeFromV100 -or $UpgradeFromV101
$profileDir = if ($Migration -or $upgrade) { Join-Path $run 'AppData/noyabox' } else { $run }
$socket = Join-Path ([IO.Path]::GetTempPath()) "$id.sock"
$previousSocket = $env:MYGO_AUTOMATION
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
        $wallpaper = if ($Name -eq 'jp' -or $Installed -eq 'PausedJP') { 'stella-background-jp' } else { 'stella-background' }
        $until = [datetime]::UtcNow.AddSeconds(12)
        while (!(Test-Path -LiteralPath "$profileDir/$wallpaper") -and !$app.HasExited -and [datetime]::UtcNow -lt $until) {
            Start-Sleep -Milliseconds 100
        }
        if (!(Test-Path -LiteralPath "$profileDir/$wallpaper")) { Write-Warning "Wallpaper unavailable for $Name" }
        if (!$Compact) {
            try { Invoke-MyGoUI wait key=event --timeout 6s --settle | Out-Null }
            catch { Write-Warning "Online banner unavailable for $Name" }
        }
    }
    Invoke-MyGoUI snapshot --full | Set-Content "$run/$Name.txt"
    Invoke-MyGoUI screenshot "$run/$Name.png"
}
function Invoke-MyGoButton([string]$Selector) {
    Invoke-MyGoUI press $Selector --settle --timeout 2s | Out-Null
}
function Test-MyGoPopup([string]$Selector, [string]$Name, [string]$Item) {
    Invoke-MyGoButton $Selector
    Invoke-MyGoUI wait --text $Item --settle --timeout 2s | Out-Null
    Save-MyGoScreen $Name
    Invoke-MyGoUI key Escape --settle | Out-Null
}
function Write-MyGoFixture([string]$Folder, [string]$Tag, [string]$Name, [string]$Version, [switch]$ManifestOnly) {
    # Metadata only. No game executable or real installation is used.
    function Get-FixtureCode([string]$Text) {
        [Convert]::ToBase64String([Security.Cryptography.MD5]::HashData([Text.Encoding]::UTF8.GetBytes($Text)))
    }
    if (!$ManifestOnly) {
        @{tag=$Tag; name=$Name; version=$Version; vc=(Get-FixtureCode "$Tag;$Name;$Version")} | ConvertTo-Json |
            Set-Content -LiteralPath "$Folder/game-launcher-config.json" -Encoding utf8NoBOM
    }
    $file = @{path="/$Name.exe"; hash='0'; size='0'; vc=(Get-FixtureCode "/$Name.exe;0;0")}
    @{name=$Tag; basis='test'; version=$Version; vc=(Get-FixtureCode "$Tag;$Version;test"); files=@($file)} |
        ConvertTo-Json -Depth 4 | Set-Content -LiteralPath "$Folder/manifest.json" -Encoding utf8NoBOM
}
try {
    $null = New-Item -Type Directory -Path $run
    Write-Host "UI artifacts $run"
    $env:CGO_ENABLED = '0'
    $exe = "$run/noyabox-dev-build.exe"
    $tags = 'devbuild,mygo_automation'
    if ($Migration -or $upgrade) {
        if ($TrayOnly -or $PSVersionTable.PSVersion -lt [version]'7.4') { throw 'Profile tests require PowerShell 7.4+ and a visible launcher' }
        if ($Migration -and $upgrade) { throw 'Use a single profile fixture' }
        $tags = 'profile_test,mygo_automation'
    }
    if ($DiagnosticOffer) { $tags += ',synthetic_offer' }
    # MyGo keys its single-instance lock by app name and package identifier, independently of the data directory.
    go build -tags $tags -trimpath -ldflags="-s -w -H=windowsgui -linkmode=internal -X github.com/egoist/mygo.packageIdentifier=cafe.stellasora.noyabox.$id -X 'github.com/stellasora-cafe/noyabox/toolbox.isolatedInstallRoot=$run'" -o $exe ./cmd/noyabox
    if ($LASTEXITCODE) { throw 'devbuild failed' }
    foreach ($entry in @{'stella-install-path'='StellaSora_CN'; 'stella-install-path-jp'='StellaSora_JP'}.GetEnumerator()) {
        $folder = New-Item -ItemType Directory -Path "$run/$($entry.Value)"
        Set-Content -LiteralPath "$run/$($entry.Key)" -NoNewline -Encoding utf8NoBOM -Value $folder.FullName
    }
    if ($Installed -in 'Single','Pair') { Write-MyGoFixture "$run/StellaSora_CN" 'StellaSora_CN' 'xtlr' '2.0.0' }
    if ($Installed -eq 'Pair') { Write-MyGoFixture "$run/StellaSora_JP" 'StellaSora_JP' 'StellaSora' '2.3.0' }
    if ($Installed -eq 'All') {
        foreach ($region in 'CN','JP','TW','EN','KR') {
            $parent = if ($region -eq 'TW') { 'StargazerGames' } else { 'YostarGames' }
            $game = if ($region -eq 'CN') { 'xtlr' } else { 'StellaSora' }
            $folder = New-Item -ItemType Directory -Force -Path "$run/$parent/StellaSora_$region"
            Write-MyGoFixture $folder.FullName "StellaSora_$region" $game '2.0.0'
            $null = New-Item -ItemType File -Path "$folder/$game.exe"
        }
        $bili = "$run/bilibili Game/StellaSora/StellaSora Game"
        $null = New-Item -ItemType Directory -Force -Path "$bili/xtlr_Data"
        $null = New-Item -ItemType File -Path "$bili/xtlr.exe"
        Set-Content "$bili/xtlr_Data/app.info" -Value "RoamingStar`nxtlr_bilibili" -NoNewline
        Set-Content "$bili/pc_package_info.txt" -Value '{"game_version":"2.0.0.0"}'
    }
    if ($Installed -eq 'PausedJP') {
        $jp = "$run/StellaSora_JP"
        $parts = New-Item -ItemType Directory -Path "$jp/.camp-stella-downloads"
        Write-MyGoFixture $parts.FullName 'StellaSora_JP' 'StellaSora' '2.3.0' -ManifestOnly
        Set-Content -LiteralPath "$jp/.camp-stella-install" -NoNewline -Value '安装游戏'
        Set-Content -LiteralPath "$jp/notes.txt" -NoNewline -Value 'keep'
        Set-Content -LiteralPath "$run/stella-launcher-region" -NoNewline -Value 'jp'
        $part = Join-Path $parts.FullName 'StellaSora.exe.0.part'
        $null = New-Item -ItemType File -Path $part
    }
    @{ dark = !$Light } | ConvertTo-Json | Set-Content -LiteralPath "$run/stella-appearance.json" -Encoding utf8NoBOM
    if ($Compact) {
        @{ launcher = @{ x=64; y=64; width=856; height=550 } } | ConvertTo-Json | Set-Content -LiteralPath "$run/window-state.json" -Encoding utf8NoBOM
    }
    $launchOptions = @{}
    if ($Migration) {
        $fakeAppData = Split-Path $profileDir
        $legacy = Join-Path $fakeAppData 'ss-cafe-tool'
        $null = New-Item -ItemType Directory -Path "$legacy/tracker" -Force
        Set-Content "$legacy/tracker/fixture.txt" -NoNewline -Value 'legacy'
        Copy-Item -Path "$run/stella-*" -Destination $legacy
        $launchOptions.Environment = @{ APPDATA = $fakeAppData }
    }
    if ($upgrade) {
        # Use the ordinary %APPDATA% profile path with the released agreement marker.
        $null = New-Item -ItemType Directory -Path $profileDir -Force
        Copy-Item "$run/stella-*" -Destination $profileDir -Recurse
        if ($Compact) { Copy-Item "$run/window-state.json" -Destination $profileDir }
        Set-Content "$profileDir/noyabox-consent.txt" -NoNewline -Encoding utf8NoBOM -Value $(if ($UpgradeFromV101) { '1.6' } else { '1.0' })
        if ($UpgradeFromV101) {
            @{Scope='1.6/diagnostics-3/ref-1/30d/hardware-3/zip-1/fixture';Choice='enabled';Release='v1.0.1'} | ConvertTo-Json -Compress | Set-Content "$profileDir/noyabox-diagnostic-choice.json" -NoNewline
            Set-Content "$profileDir/noyabox-diagnostic-consent" -Value 'expired-test-grant' -NoNewline
        }
        Set-Content "$profileDir/stella-download-limit" -NoNewline -Encoding utf8NoBOM -Value '10'
        $launchOptions.Environment = @{ APPDATA = (Split-Path $profileDir) }
    }
    if ($TrayOnly) {
        Set-Content "$run/noyabox-consent.txt" -NoNewline -Value '1.7'
        $launchOptions.ArgumentList = @('--camp-tray')
    }
    $openWindow = {
        param([string]$Log)
        $env:MYGO_DEV_BACKGROUND = '1'
        $env:MYGO_AUTOMATION = $socket
        $app = Start-Process -FilePath $exe -WorkingDirectory $run -PassThru -WindowStyle Hidden -RedirectStandardError "$run/$Log" @launchOptions
        $env:MYGO_AUTOMATION = $previousSocket
        $env:MYGO_DEV_BACKGROUND = $previousBackground
        $deadline = [datetime]::UtcNow.AddSeconds(25)
        while (!(Test-Path -LiteralPath $socket)) {
            if ($app.HasExited -or [datetime]::UtcNow -gt $deadline) {
                Get-Content "$run/$Log"
                throw 'MyGo automation socket unavailable'
            }
            Start-Sleep -Milliseconds 100
        }
        Invoke-MyGoUI open --socket $socket
        $connected = $true
    }
    . $openWindow 'stderr.log'
    if ($Migration) {
        Invoke-MyGoUI wait key=migration-copy --settle --timeout 5s | Out-Null
        Save-MyGoScreen migration
        if (Test-Path -LiteralPath $profileDir) { throw 'New directory created before the choice' }
        Invoke-MyGoButton "key=migration-$($Migration.ToLowerInvariant())"
        Invoke-MyGoUI wait key=noyabox-terms --settle --timeout 5s | Out-Null
        if ($Migration -eq 'Copy') {
            if ((Test-Path $legacy) -or (Get-Content "$profileDir/tracker/fixture.txt" -Raw) -ne 'legacy') { throw 'Migration did not move the old profile' }
        } elseif ((Test-Path "$profileDir/tracker/fixture.txt") -or (Get-Content "$legacy/tracker/fixture.txt" -Raw) -ne 'legacy') {
            throw 'Fresh start did not preserve the separate old profile'
        }
    }
    if ($TrayOnly) {
        Invoke-MyGoUI trays | Set-Content "$run/trays.txt"
        Invoke-MyGoUI tray --id noyabox '旅人营地' | Out-Null
        Invoke-MyGoUI wait key=camp-login --settle --timeout 5s | Out-Null
        Save-MyGoScreen tray-start
        Invoke-MyGoButton key=dismiss
    } else {
        Invoke-MyGoUI wait key=noyabox-terms --settle --timeout 5s | Out-Null
        if ($upgrade) {
            Invoke-MyGoUI wait --text '工具箱协议更新' --settle --timeout 5s | Out-Null
            Save-MyGoScreen renewal
            if (Select-String -LiteralPath "$run/renewal.txt" -SimpleMatch -Quiet -Pattern '欢迎使用尘沙工具箱','key=report-accept') { throw 'Unexpected onboarding or early offer' }
        } else {
            Save-MyGoScreen welcome
        }
        $offerClock = [Diagnostics.Stopwatch]::StartNew()
        Invoke-MyGoButton key=agreement-accept
        if ($upgrade -and ((Get-Content "$profileDir/noyabox-consent.txt" -Raw) -cne '1.7' -or
            (Get-Content "$profileDir/stella-download-limit" -Raw) -cne '10')) { throw 'Incorrect upgraded profile' }
    }
    if ($DiagnosticOffer) {
        Invoke-MyGoUI wait key=report-decline --settle --timeout 40s | Out-Null
        if ($UpgradeFromV101 -and $env:NOYABOX_RETRY_OFFER -eq '1') {
            if ($offerClock.Elapsed.TotalSeconds -lt 10) { throw 'Missing first HEAD timeout or retry delay' }
            Write-Host "Recovered after $($offerClock.ElapsedMilliseconds) ms"
        }
        if (Test-Path "$profileDir/noyabox-diagnostic-consent") { throw 'Agreement granted telemetry' }
        if ($upgrade) { Save-MyGoScreen upgrade-offer } else { Save-MyGoScreen startup-offer }
        Invoke-MyGoButton key=report-details
        Save-MyGoScreen offer-details
        Invoke-MyGoButton key=report-back
        if ($CrashRecovery -eq 'Automatic') {
            Invoke-MyGoButton key=report-accept
            if (!(Test-Path "$profileDir/noyabox-diagnostic-consent")) { throw 'Missing test grant' }
        } else {
            Invoke-MyGoButton key=report-decline
            if (Test-Path "$profileDir/noyabox-diagnostic-consent") { throw 'Refusal created approval' }
        }
        Invoke-MyGoUI wait --gone key=report-accept --settle --timeout 3s | Out-Null
    }
    Invoke-MyGoUI wait key=settings --settle --timeout 2s | Out-Null
    Save-MyGoScreen launcher
    if ($CrashRecovery) {
        if (!$DiagnosticOffer -or $env:NOYABOX_NATIVE_CRASH -ne '1' -or $env:NOYABOX_SYNTHETIC_RECEIVER -notmatch '^http://127[.]0[.]0[.]1:[1-9][0-9]{0,4}$') { throw 'Requires isolated crash fixture' }
        Invoke-MyGoButton key=settings
        Invoke-MyGoButton key=settings-about
        Invoke-MyGoButton key=diagnostics
        Invoke-MyGoButton key=crash-fixture
        if (!$app.WaitForExit(10000) -or $app.ExitCode -ne 2 -or !(Test-Path "$profileDir/noyabox-crash.bin")) { throw 'Expected protected crash and actual panic exit' }
        Invoke-MyGoUI close
        $connected = $false
        $socket = Join-Path ([IO.Path]::GetTempPath()) "$id-restart.sock"
        . $openWindow 'restart.log'
        Invoke-MyGoUI wait --text '工具箱上次意外退出' --settle --timeout 40s | Out-Null
        if (Test-Path "$profileDir/noyabox-crash.bin") { throw 'Crash not consumed on restart' }
        if ($CrashRecovery -ne 'Automatic') {
            Save-MyGoScreen crash-question
            $text = Get-Content -Raw "$run/crash-question.txt"
            if ($text -match '问题 ID|copy-issue|report-accept' -or !$text.Contains('要上传这次崩溃报告吗') -or !$text.Contains('key=report-once')) { throw 'Unexpected crash question' }
        }
        if ($CrashRecovery -eq 'Decline') {
            Invoke-MyGoButton key=report-cancel
            Invoke-MyGoUI wait --gone key=report-once --settle --timeout 4s | Out-Null
            Invoke-MyGoUI tray --id noyabox '退出工具箱' | Out-Null
            if (!$app.WaitForExit(5000)) { throw 'Expected normal exit' }
            Invoke-MyGoUI close
            $connected = $false
            $socket = Join-Path ([IO.Path]::GetTempPath()) "$id-declined.sock"
            . $openWindow 'declined.log'
            Invoke-MyGoUI wait key=settings --settle --timeout 8s | Out-Null
            Start-Sleep -Seconds 5
            Save-MyGoScreen crash-declined
            if (Select-String -Quiet -LiteralPath "$run/crash-declined.txt" -Pattern 'report-once|report-accept|copy-issue|工具箱上次意外退出') { throw 'Repeated crash prompt' }
            Write-Output 'CRASH Decline'
        } else {
            if ($CrashRecovery -eq 'Manual') {
                Invoke-MyGoButton key=report-once
                Invoke-MyGoUI wait --text '确认上传' --settle --timeout 12s | Out-Null
                Save-MyGoScreen crash-preview
                if (Select-String -Quiet -LiteralPath "$run/crash-preview.txt" -Pattern '问题 ID|copy-issue|DO_NOT_SEND|自动报告|首次开启即发送') { throw 'Bad preview' }
                Invoke-MyGoButton key=report-confirm
            }
            Invoke-MyGoUI wait key=copy-issue --settle --timeout 15s | Out-Null
            Save-MyGoScreen crash-received
            $text = Get-Content -Raw "$run/crash-received.txt"
            if ($text -notmatch '问题 ID\s+([a-f0-9]{32})' -or !$text.Contains('index out of range') -or $text.Contains('key=report-once')) { throw 'Missing crash receipt' }
            Write-Output "CRASH $CrashRecovery $($Matches[1])"
            Invoke-MyGoButton key=copy-issue
            Invoke-MyGoUI wait --text '已复制' --settle --timeout 5s | Out-Null
            Invoke-MyGoButton key=report-cancel
        }
        if ((Test-Path "$profileDir/noyabox-diagnostic-consent") -ne ($CrashRecovery -eq 'Automatic')) { throw 'Changed telemetry choice' }
    }
    elseif ($Scenario) { & $Scenario }
    elseif ($Migration) {
        Invoke-MyGoUI tray --id noyabox '退出工具箱' | Out-Null
        if (!$app.WaitForExit(5000)) { throw 'Profile test did not exit' }
        Invoke-MyGoUI close
        $connected = $false
        $socket = Join-Path ([IO.Path]::GetTempPath()) "$id-reopen.sock"
        . $openWindow 'reopen.log'
        Invoke-MyGoUI wait key=settings --settle --timeout 5s | Out-Null
        Invoke-MyGoUI snapshot -i | Set-Content "$run/profile-reopened.txt"
    }
    elseif ($Installed -eq 'All') {
        Invoke-MyGoUI wait key=local-games --settle | Out-Null
        Invoke-MyGoButton key=local-games
        Invoke-MyGoUI wait key=local-kr --settle | Out-Null
        Save-MyGoScreen six-games
        Invoke-MyGoButton key=local-bili
        Invoke-MyGoUI wait --text '星塔旅人 · B服' --settle | Out-Null
        Invoke-MyGoButton key=region-patch
        Invoke-MyGoUI wait --text '国服反和谐' --settle | Out-Null
        Save-MyGoScreen bili-patch
        Invoke-MyGoButton key=back
        Invoke-MyGoButton key=settings
        Invoke-MyGoUI wait key=repair --settle | Out-Null
        Invoke-MyGoUI wait key=uninstall --settle | Out-Null
        Invoke-MyGoUI wait --gone key=bili-launcher --timeout 2s --settle | Out-Null
        Save-MyGoScreen bili-settings
        Invoke-MyGoButton key=settings-home
        Save-MyGoScreen six-preferences
        Invoke-MyGoButton key=dismiss
        foreach ($client in 'tw','intl','kr') {
            Invoke-MyGoButton key=local-games
            Invoke-MyGoButton "key=local-$client"
            Invoke-MyGoUI wait --gone key=region-patch --timeout 2s --settle | Out-Null
            Save-MyGoScreen "home-$client"
        }
        Invoke-MyGoButton key=downloads
        Save-MyGoScreen six-downloads
        Invoke-MyGoButton key=detect-games
        Invoke-MyGoUI wait key=installed-list --settle | Out-Null
        Save-MyGoScreen detected
        if ((Select-String -LiteralPath "$run/detected.txt" -Pattern 'key=use-(cn|jp|bili|tw|intl|kr)\b').Count -ne 6) {
            throw 'Expected six detected clients'
        }
    }
    elseif ($Installed -eq 'PausedJP') {
        Invoke-MyGoUI wait --text '继续下载' --settle --timeout 3s | Out-Null
        Invoke-MyGoButton key=settings
        Invoke-MyGoButton key=uninstall
        Invoke-MyGoUI wait --text '清除日服未完成的下载吗？' --settle --timeout 2s | Out-Null
        Invoke-MyGoButton key=cancel-write
        if (!(Test-Path -LiteralPath $part)) { throw 'Cancellation removed a partial download' }
        Invoke-MyGoButton key=dismiss
        Invoke-MyGoButton key=more
        Save-MyGoScreen paused-menu
        Invoke-MyGoButton key=more-uninstall
        Invoke-MyGoUI wait --text '清除日服未完成的下载吗？' --settle --timeout 2s | Out-Null
        Save-MyGoScreen paused-confirm
        Invoke-MyGoButton key=confirm-write
        Invoke-MyGoUI wait --text '已清除未完成的下载' --settle --timeout 4s | Out-Null
        Invoke-MyGoUI wait --text '尚未安装游戏' --settle --timeout 2s | Out-Null
        Save-MyGoScreen removed
        if ((Test-Path -LiteralPath $parts.FullName) -or (Test-Path -LiteralPath "$jp/.camp-stella-install") -or
            (Test-Path -LiteralPath "$run/stella-install-path-jp") -or (Get-Content -LiteralPath "$jp/notes.txt") -ne 'keep') {
            throw 'Incorrect paused download cleanup'
        }
    }
    else {
        Invoke-MyGoUI pointer move 420 25 --settle | Out-Null
        Save-MyGoScreen title-hover
        Invoke-MyGoUI pointer move 420 125 --settle | Out-Null
        Save-MyGoScreen title-rest
        if ($Installed -ne 'Empty') {
            Test-MyGoPopup key=more more '打开游戏目录'
        }
        Invoke-MyGoButton key=downloads
        Save-MyGoScreen downloads
        Invoke-MyGoButton key=slot-jp
        Save-MyGoScreen download-jp
        Invoke-MyGoButton key=installed
        Save-MyGoScreen installed
        Invoke-MyGoButton key=settings
        Save-MyGoScreen settings
        Invoke-MyGoButton key=settings-camp
        Invoke-MyGoUI wait key=camp-login --settle | Out-Null
        Save-MyGoScreen camp
        Invoke-MyGoButton key=camp-login
        Invoke-MyGoUI wait key=trekker-camp-terms --settle | Out-Null
        Save-MyGoScreen camp-agreement
        Invoke-MyGoButton key=agreement-decline
        Invoke-MyGoUI wait --gone key=agreement-decline --settle | Out-Null
        if (Test-Path "$run/camp-consent.txt") { throw 'Decline saved Camp consent' }
        Invoke-MyGoButton key=settings-home
        Save-MyGoScreen preferences
        if ($Installed -eq 'Pair') {
            Invoke-MyGoButton 'key=日服'
            Save-MyGoScreen preferences-jp
            if (!(Select-String -LiteralPath "$run/preferences-jp.txt" -Quiet -Pattern '\[radio\] "日服".*checked')) {
                throw 'Home region slider did not change selection'
            }
        }
        Invoke-MyGoButton key=diagnostics
        Save-MyGoScreen diagnostics
        Invoke-MyGoButton key=back
        Invoke-MyGoUI wait key=show-news --settle --timeout 2s | Out-Null
        Invoke-MyGoButton key=settings-about
        Invoke-MyGoUI wait key=about-camp --settle --timeout 2s | Out-Null
        Save-MyGoScreen about
        Invoke-MyGoButton key=third-party-notices
        Invoke-MyGoUI wait key=close-notices --settle --timeout 2s | Out-Null
        Save-MyGoScreen notices
        Invoke-MyGoUI key Escape --settle | Out-Null
        Invoke-MyGoUI wait key=third-party-notices --settle --timeout 2s | Out-Null
        Invoke-MyGoButton key=dismiss
        Invoke-MyGoUI wait key=installed --settle --timeout 2s | Out-Null
        Invoke-MyGoButton key=catalogue
        Save-MyGoScreen download-return
        if (!(Select-String -LiteralPath "$run/download-return.txt" -Quiet -Pattern 'key=slot-jp selected')) {
            throw 'Settings lost the selected package on return'
        }
        Invoke-MyGoButton key=back
        if ($Installed -eq 'Pair') {
            Invoke-MyGoButton key=local-games
            Save-MyGoScreen local-games
            Invoke-MyGoButton key=local-jp
            Save-MyGoScreen jp
            Invoke-MyGoButton key=region-patch
            Save-MyGoScreen localization
            Invoke-MyGoButton key=back
            Invoke-MyGoButton key=local-games
            Invoke-MyGoButton key=local-cn
        }
        if ($Installed -ne 'Empty') {
            Invoke-MyGoButton key=region-patch
            Save-MyGoScreen patch
            Test-MyGoPopup key=import-package import-package '从已解压目录导入'
            Test-MyGoPopup key=maintenance maintenance '打开备份目录'
            Invoke-MyGoButton key=back
        }
        Invoke-MyGoButton key=tools
        Invoke-MyGoUI wait --text '卡池保底' --settle | Out-Null
        Save-MyGoScreen tracker
        Invoke-MyGoButton key=close-history-guide
        Invoke-MyGoUI wait key=show-history-guide --settle | Out-Null
        Save-MyGoScreen tracker-dismissed
        Test-MyGoPopup key=tracker-server servers '日服'
        Invoke-MyGoUI wheel 760 480 0 240 --settle | Out-Null
        Save-MyGoScreen tracker-scroll
        Invoke-MyGoButton 'key=nav-招募记录'
        Invoke-MyGoButton key=show-history-guide
        Invoke-MyGoUI wait key=close-history-guide --settle | Out-Null
        Save-MyGoScreen records
        Invoke-MyGoButton 'key=详细记录'
        Save-MyGoScreen records-detail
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
        Invoke-MyGoUI tray-menu --id noyabox | Set-Content "$run/tray.txt"
        Invoke-MyGoUI press key=close | Out-Null
        Invoke-MyGoUI tray --id noyabox '旅人营地' | Out-Null
        Invoke-MyGoUI wait key=camp-login --settle | Out-Null
        Save-MyGoScreen tray-restore
    }
} finally {
    $env:MYGO_AUTOMATION = $previousSocket
    $env:MYGO_DEV_BACKGROUND = $previousBackground
    $env:CGO_ENABLED = $previousCGO
    if ($connected) {
        try { Invoke-MyGoUI tray --id noyabox '退出工具箱' | Out-Null } catch { Write-Warning $_ }
        try { Invoke-MyGoUI close } catch { Write-Warning $_ }
    }
    if ($app -and !$app.HasExited) {
        $null = $app.CloseMainWindow()
        if (!$app.WaitForExit(5000)) { $app.Kill(); $app.WaitForExit() }
    }
    if (Test-Path -LiteralPath $socket) { Remove-Item -LiteralPath $socket -Force }
    Pop-Location
}
