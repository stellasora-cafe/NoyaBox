# Requires the synthetic loopback receiver. No real profile or hardware.
$ErrorActionPreference = 'Stop'
if ($env:NOYABOX_SYNTHETIC_RECEIVER -notmatch '^http://127\.0\.0\.1:[1-9][0-9]{0,4}$') { throw 'Missing local test receiver' }
& "$PSScriptRoot/mygo-ui.ps1" -Compact -DiagnosticOffer -Scenario {
    Invoke-MyGoButton key=settings
    Invoke-MyGoButton key=settings-about
    Invoke-MyGoButton key=diagnostics
    if ($env:NOYABOX_QUOTA_FIXTURE -eq '1') {
        # The isolated receiver has exhausted both background pools.
        Invoke-MyGoButton key=reports-switch
        Invoke-MyGoUI wait key=report-accept --settle --timeout 8s | Out-Null
        Invoke-MyGoButton key=report-accept
        Invoke-MyGoButton key=patch-fixture
        Invoke-MyGoUI wait --text '未接收' --settle --timeout 16s | Out-Null
        Invoke-MyGoUI wait key=report-once --settle --timeout 8s | Out-Null
        Save-MyGoScreen quota-refused
        Invoke-MyGoButton key=report-once
        Invoke-MyGoUI wait --text '确认上传' --settle --timeout 12s | Out-Null
        Save-MyGoScreen quota-preview
        foreach ($name in 'quota-refused','quota-preview') {
            if (Select-String -Quiet -LiteralPath "$run/$name.txt" -Pattern 'key=copy-issue|问题 ID\s+[a-f0-9]{32}') { throw 'ID before receipt' }
        }
        Invoke-MyGoButton key=report-confirm
        Invoke-MyGoUI wait key=copy-issue --settle --timeout 16s | Out-Null
        Save-MyGoScreen quota-received
        $text = Get-Content -Raw "$run/quota-received.txt"
        if ($text -notmatch '问题 ID\s+([a-f0-9]{32})' -or !$text.Contains('zip: not a valid zip file')) { throw 'Missing receipt after manual retry' }
        Write-Output "QUOTA $($Matches[1])"
        Invoke-MyGoButton key=report-cancel
        Invoke-MyGoButton key=reports-switch
        return
    }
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
    # Fill the second automatic slot with an independent sharing violation.
    Invoke-MyGoButton key=report-fixture
    Invoke-MyGoUI wait key=copy-issue --settle --timeout 16s | Out-Null
    Save-MyGoScreen second-auto
    $seen = @($singleId, $newId[0])
    $second = @([regex]::Matches((Get-Content -Raw "$run/second-auto.txt"), '问题 ID\s+([a-f0-9]{32})') | ForEach-Object { $_.Groups[1].Value } | Where-Object { $_ -notin $seen } | Sort-Object -Unique)
    if ($second.Count -ne 1) { throw 'Second automatic receipt missing' }
    Write-Output "SECOND $($second[0])"
    Invoke-MyGoButton key=report-cancel
    # A new operation remains manually reportable, even with telemetry on.
    Invoke-MyGoButton key=patch-fixture
    Invoke-MyGoUI wait key=report-once --settle --timeout 12s | Out-Null
    Save-MyGoScreen after-limit
    Invoke-MyGoButton key=report-once
    Invoke-MyGoUI wait --text '确认上传' --settle --timeout 12s | Out-Null
    Save-MyGoScreen after-limit-preview
    foreach ($name in 'after-limit','after-limit-preview') {
        if (Select-String -Quiet -LiteralPath "$run/$name.txt" -Pattern 'key=copy-issue|问题 ID\s+[a-f0-9]{32}') { throw 'Premature issue ID after limit' }
    }
    Invoke-MyGoButton key=report-confirm
    Invoke-MyGoUI wait key=copy-issue --settle --timeout 16s | Out-Null
    Save-MyGoScreen after-limit-received
    $sent = Get-Content -Raw "$run/after-limit-received.txt"
    $seen += $second[0]
    $third = @([regex]::Matches($sent, '问题 ID\s+([a-f0-9]{32})') | ForEach-Object { $_.Groups[1].Value } | Where-Object { $_ -notin $seen } | Sort-Object -Unique)
    if ($third.Count -ne 1 -or $sent.Contains('key=report-once')) { throw 'Manual receipt after limit missing or duplicate action' }
    Write-Output "AFTER_LIMIT $($third[0])"
    Invoke-MyGoButton key=report-cancel
    Invoke-MyGoButton key=reports-switch
    Save-MyGoScreen auto-disabled
}
