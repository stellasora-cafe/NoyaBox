# Requires the synthetic loopback receiver. No real profile or hardware.
$ErrorActionPreference = 'Stop'
if ($env:NOYABOX_SYNTHETIC_RECEIVER -notmatch '^http://127\.0\.0\.1:[1-9][0-9]{0,4}$') { throw 'Missing local test receiver' }
& "$PSScriptRoot/mygo-ui.ps1" -Compact -DiagnosticOffer -Scenario {
    Invoke-MyGoButton key=settings
    Invoke-MyGoButton key=settings-about
    Invoke-MyGoButton key=diagnostics
    Invoke-MyGoButton key=patch-fixture
    Invoke-MyGoUI wait key=report-once --settle --timeout 12s | Out-Null
    Save-MyGoScreen offline
    $text = Get-Content -Raw -LiteralPath "$run/offline.txt"
    if ($text -match '问题 ID|copy-issue' -or !$text.Contains('zip: not a valid zip file')) { throw 'Unexpected local fault' }
    Invoke-MyGoButton key=report-once
    Invoke-MyGoUI wait --text '确认上传' --settle --timeout 12s | Out-Null
    Save-MyGoScreen before-upload
    if (Select-String -Quiet -LiteralPath "$run/before-upload.txt" -Pattern '问题 ID|copy-issue') { throw 'Premature ID' }
    Invoke-MyGoButton key=report-confirm
    Invoke-MyGoUI wait key=copy-issue --settle --timeout 16s | Out-Null
    Save-MyGoScreen received
    $text = Get-Content -Raw -LiteralPath "$run/received.txt"
    if ($text -notmatch '问题 ID\s+([a-f0-9]{32})' -or !$text.Contains('zip: not a valid zip file')) { throw 'Receipt missing' }
    $singleId = $Matches[1]
    Write-Output "RECEIVED $singleId"
    Invoke-MyGoButton key=copy-issue
    Invoke-MyGoUI wait --text '已复制' --settle --timeout 6s | Out-Null
    Invoke-MyGoButton key=report-confirm
    Invoke-MyGoButton key=report-confirm
    Invoke-MyGoUI wait --text '只保存到本机' --settle --timeout 8s | Out-Null
    Save-MyGoScreen local-export
    Invoke-MyGoButton key=report-cancel
    Invoke-MyGoButton key=reports-switch
    Invoke-MyGoUI wait key=report-accept --settle --timeout 8s | Out-Null
    Invoke-MyGoButton key=report-accept
    Save-MyGoScreen auto-enabled
    Invoke-MyGoButton key=patch-fixture
    Invoke-MyGoUI wait key=copy-issue --settle --timeout 16s | Out-Null
    Save-MyGoScreen auto-received
    $auto = Get-Content -Raw -LiteralPath "$run/auto-received.txt"
    $refs = [regex]::Matches($auto, '问题 ID\s+([a-f0-9]{32})') | ForEach-Object { $_.Groups[1].Value } | Sort-Object -Unique
    $newId = @($refs | Where-Object { $_ -ne $singleId })
    if ($newId.Count -ne 1 -or $auto.Contains('key=report-once')) { throw 'Missing distinct automatic receipt' }
    Write-Output "AUTOMATIC $($newId[0])"
    Invoke-MyGoButton key=report-cancel
    Invoke-MyGoButton key=reports-switch
    Save-MyGoScreen auto-disabled
}
