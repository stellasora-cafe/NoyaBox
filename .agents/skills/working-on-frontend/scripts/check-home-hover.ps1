#Requires -Version 7.0
[CmdletBinding()]
param([switch]$Light)

$ErrorActionPreference = 'Stop'
$runner = Join-Path $PSScriptRoot '../../../../tools/mygo-ui.ps1'
& $runner -Installed Pair -Light:$Light -Scenario {
    # The runner owns the simulated clients, the session and the output directory.
    function Move-OffTrigger([string]$Key) {
        # Keep the title bar's blur constant when sampling the bell.
        if ($Key -eq 'news') {
            Invoke-MyGoUI pointer move 440 25 --settle | Out-Null
        } else {
            Invoke-MyGoUI pointer move 690 214 --settle | Out-Null
        }
    }

    Move-OffTrigger news
    Save-MyGoScreen idle
    $initial = Get-Content -LiteralPath "$run/idle.txt"
    if (!($initial -match 'key=news .*收起游戏资讯')) {
        throw '请在能展开首页资讯的宽窗口下运行。'
    }

    foreach ($key in 'news', 'more', 'local-games') {
        $entry = $initial | Select-String -Pattern "key=$key .*bounds=([\d.]+),([\d.]+),([\d.]+)x([\d.]+)"
        if (@($entry).Count -ne 1) { throw "请检查 idle.txt 中的控件 key=$key" }
        $bounds = $entry.Matches[0].Groups
        $x = [int]([double]$bounds[1].Value + [double]$bounds[3].Value / 2)
        $y = [int]([double]$bounds[2].Value + [double]$bounds[4].Value / 2)
        Invoke-MyGoUI pointer move $x $y --settle | Out-Null
        Save-MyGoScreen "$key-hover"
        Invoke-MyGoButton "key=$key"
        Move-OffTrigger $key
        if ($key -eq 'news') {
            Save-MyGoScreen news-closed
            if (!(Select-String -LiteralPath "$run/news-closed.txt" -Quiet -Pattern 'key=news .*显示游戏资讯')) {
                throw '未能收起游戏资讯'
            }
            Invoke-MyGoButton key=news
            Move-OffTrigger news
        }
        Save-MyGoScreen "$key-open"
        $expected = switch ($key) {
            'news'        { 'key=news .*收起游戏资讯' }
            'more'        { 'key=more-uninstall ' }
            'local-games' { 'key=local-jp ' }
        }
        if (!(Select-String -LiteralPath "$run/$key-open.txt" -Quiet -Pattern $expected)) {
            throw "移开指针后未找到 $key 对应内容"
        }
        if ($key -ne 'news') { Invoke-MyGoUI key Escape --settle | Out-Null }
    }
    Move-OffTrigger news
    Save-MyGoScreen after
}
