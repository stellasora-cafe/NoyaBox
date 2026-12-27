# 星塔旅人 Windows 自适应补丁

尘沙工具箱按区服、游戏版本和客户端版本选取签名基础包。国服官服和 B 服共用 `CN` 包，各自核对实际安装的游戏。日服使用 `JP` 包。**游戏大版本变化时，可以重新审核资源并发布新基础包，沿用已支持该协议的工具箱。** 新版本仍须满足工具箱的官方版本查询、目标文件、模块、运行库调用和安装协议。变更这些接口或基础包信任公钥时，应先评估是否需要升级工具箱。

| 变化 | 维护方式 |
| --- | --- |
| 同一版本内的兼容官方差分 | 保留基础包，按当前官方原件在本机合并。遇到冲突则暂停安装。 |
| 日服累积资源修正 | 按[日服热更流程](JP-HOTFIX.md)制作与当前 `resources.pack` 匹配的修正包。 |
| 游戏或客户端升级、替换整套资源、更新运行库 | 重新观测、审核及制包，按[基础包签名流程](../packfeed/README.md)生成清单、分片和离线 ZIP。 |
| 工具箱程序更新 | 使用[独立的应用更新清单](../updatefeed/README.md)，版本号和补丁分别管理。 |

**预发包可以提前下载。维护期间如果本地仍是制包时的差分，只开放预检。** 玩家拿到后续官方差分并完成更新，或开服后官方仍使用这一版清单时，才允许安装。每次正式安装都会在提交前再次核对官方版本。网络不可用时不会安装，已安装文件验证及还原可离线完成。

## 尘沙工具箱集成版

1. 游戏更新前，先用原安装工具还原旧补丁。若已经带补丁更新，请先完成官方修复和游戏内校验。保留原备份，不把旧文件覆盖到新版游戏。
2. 在对应区服的补丁页面打开「更多维护 → 刷新状态」。维护期间若已识别新版并有匹配的基础包，可选「预载自适应包」。预载只缓存文件。
3. 在游戏内完成更新与校验，退出游戏，刷新状态，选好模块并点击「安装自适应补丁」。提示基础包变更时先还原再安装。验证和还原可以离线进行，安装时仍需联网核对官方版本。

也可以通过「导入离线包」选择 `packfeed` 生成的 ZIP，或含 `adaptive.json`、`resources.pack` 和 `runtime.pack` 的目录。签名绑定区服、版本、官方基线和两个包的摘要、长度及分片。缺少签名文件的旧版 ZIP 只能匹配工具箱已有的可信摘要。工具箱忽略独立安装程序。

## 独立安装器

`assemble.py` 的 `frozen/` 下是独立安装器 ZIP。它把两个包的摘要编入 EXE，只处理封装时选定的区服。`packfeed` 生成的工具箱导入 ZIP 可能与它同名，务必分目录保存并注明用途。B 服请使用工具箱的 B 服入口。

- Windows 10 / 11 x64。玩家无需安装 Python、Go 或额外脚本环境。双击压缩包内解压出的安装器，按回车选择主程序文件，或粘贴目录。选择文件仅用于定位。
- 只写本区服清单允许的游戏数据文件。原件、状态及合并明细按游戏目录隔离保存在 `%LOCALAPPDATA%\StellaSoraCafe\Adaptive`。请保留这些文件直至还原。
- 不改程序文件、启动器、官方校验清单、账号、服务器或版本记录。旧版补丁须先用原工具还原。如果已带补丁更新，先做官方修复并完成游戏内校验。
- 请把 EXE、`resources.pack` 和 `runtime.pack` 一起解压到游戏目录以外。使用同一工具安装与还原，避免混用两套备份目录。

## 发布人员的输入

准备对应客户端的离线资源副本、两套审核后的构建器，以及设置不同 `PYTHONHASHSEED` 独立构建和回读通过的两份产物。真实游戏保持关闭。制作时不用登录游戏，不能将打过补丁的资源当作官方原件。上版的备份只在逐文件校验通过后用于还原离线基线。

| 参数 | 目录约定 |
| --- | --- |
| `--baseline` | 下有 `StellaSora_JP` 与 `StellaSora_CN`。各服 `Persistent_Store/ss_win.mani` 使用官方有效清单原始字节。差分 N 大于 0 时取 `p_N_m.ss_win.mani`，零差分取完整 `ss_win.mani`。资源按安装层和热更层分开。 |
| `--engine` | 下有 `jp-loc/stella_loc`、`cn-uncensor/stella_uncensor` 和审核资料。包含该版脚本名、选择项、字体绑定、图文分区、加载优先级和对象映射。 |
| `--specs` | `index.py` 从两套构建器分别导出的 `index-JP.json`、`index-CN.json`。 |
| `--first`、`--second` | 各自下有 `JP`、`CN`，资源相对路径与客户端一致。两个目录内的产物必须独立。 |
| `--snapshot` | `observe.ps1` 输出的时间戳目录，每个选定区服下有 `observation.json`、官方清单和资源索引。 |
| `--review` | 审核后的 JSON 文件。每个待构建区服一条记录。只有复现游戏 2.3.0、客户端 2.0.0 且差分号大于 0 的旧流程可省略。 |
| `--regions` | 默认 `JP CN`，也可只传 `JP` 或 `CN`。B 服复用 `CN`，无需另建一份。 |
| `--crt` | Visual Studio 的 x64 Redistributable 目录。两个 vcruntime 文件须与 CPython 自带版本一致。 |
| `--out` | 尚不存在的新目录，放在所有输入目录外。 |

新大版本仍需要审核新增文本、图层、精灵与依赖。不要把旧版脚本或美术映射直接套给结构不同的新版本。`make_pack.py` 编译已审核的修改，不猜测未知剧情或图中文字。

## 为新版本准备基础包

以下例子使用游戏 `3.0.0`、客户端 `2.9.0`，仅演示参数。请在仓库根目录用 PowerShell 7 操作，使用实际观测值。所有构建、签名命令只生成本地文件。线上资源变更需要单独授权。

### 1. 分服观测

`observe.ps1` 在空白临时目录中查询官方服务。游戏版本和客户端版本分别填写三段数字，各服可以不同。省略参数时仍使用旧版的 `2.3.0` 和 `2.0.0`。仅维护日服时使用 `-Regions JP`，仅维护国服及 B 服时使用 `-Regions CN`。

```powershell
$w = Join-Path $PWD 'build\adaptive-next'
$query = @{
    OutputRoot = "$w\observations"
    Regions = @('JP', 'CN')
    JPGame = '3.0.0'
    JPClient = '2.9.0'
    CNGame = '3.0.0'
    CNClient = '2.9.0'
}
.\tools\adaptive\observe.ps1 @query
```

读取各服 `observation.json` 的 `diff`。若为 `0`，本次已取完整官方清单。若大于 `0`，在 `$query` 中加入对应的 `JPFirst` 或 `CNFirst` 后重新观测，起始号可直接填当前差分号。省略起始号时，有差分的区服只查询版本。不要使用缺少有效清单的快照制包。

### 2. 审查构建目标

维护期和开服后都能制作基础包。将各服观测的 `maintenance` 原样写入审核记录。维护期间为 `true`，开服后必须显式填写 `false`。旧审核记录省略时仅匹配维护期。制包和封存时都会核对该字段。

对游戏与客户端版本、原件路径和层级、字体引用、图文选区及资源依赖做新一轮核对。日服需检查脚本槽位和语言键，国服需检查安装层与热更层的加载顺序。使用两套独立输出目录，以不同 `PYTHONHASHSEED` 构建并回读。设置 `$before` 为上一步完整观测目录，`$crt` 为上表中的 CRT 目录。

```powershell
$stamp = [DateTime]::UtcNow.ToString('yyyyMMdd-HHmmss')
$specs = Join-Path $w "specs-$stamp"
$dest = Join-Path $w "assembly-$stamp"
$env:PYTHONHASHSEED = '1'
$env:GOMAXPROCS = '2'
$py = @('run', '--offline', '--no-project', '--python', '3.12.15', '--with-requirements', '.\tools\adaptive\requirements.txt', 'python', '-B', '-X', 'utf8', '-u')
foreach ($tag in $query.Regions) {
    uv @py .\tools\adaptive\index.py $tag "$w\engine" $specs
    if ($LASTEXITCODE) { throw '导出失败' }
    $obs = Get-Content -Raw -LiteralPath "$before\$tag\observation.json" | ConvertFrom-Json
    $catalog = if ($obs.diff -eq 0) { 'ss_win.mani' } else { "p_$($obs.diff)_m.ss_win.mani" }
    Get-FileHash -Algorithm SHA256 -LiteralPath "$before\$tag\$catalog", "$specs\index-$tag.json"
}
```

逐项检查导出的索引与官方原件，核对目标范围、原件哈希及修改模式。把结果写入 `$w\review.json`。下例仅含日服，构建两服时须在顶层增加相同格式的 `CN` 记录。替换示例中的版本、修订号、差分号和摘要。`res_ver` 是字符串，`revision` 和 `diff_no` 是整数。

```json
{
  "JP": {
    "maintenance": true,
    "game_version": "3.0.0",
    "client": "2.9.0",
    "res_ver": "1234567890",
    "revision": 200,
    "diff_no": 0,
    "catalog_sha256": "<有效官方清单的 64 位小写十六进制 SHA-256>",
    "index_sha256": "<index-JP.json 原始字节的 64 位小写十六进制 SHA-256>"
  }
}
```

`revision` 来自官方观测的 `revision`，`diff_no` 对应 `diff`。不要用整份 ZIP 的摘要替代清单或索引摘要，也不要把审核文件当作对外签名清单。

### 3. 制包、复核、签名

```powershell
$regions = $query.Regions
uv @py .\tools\adaptive\assemble.py --regions @regions --review "$w\review.json" --baseline "$w\pre" --engine "$w\engine" --specs $specs --first "$w\build1" --second "$w\build2" --snapshot $before --crt $crt --out $dest
if ($LASTEXITCODE) { throw '制包失败' }
.\tools\adaptive\observe.ps1 @query
```

1. `assemble.py` 比对工作副本、官方观测、目标索引、审核文件和两套构建产物。检查 `verified-<区服>.json` 及 `rule-check-<区服>.json`。封包后再次核对维护状态、版本、修订、有效清单摘要。任何一项变化都要重新确认基线。
2. 审核 `runtime.pack` 中的解释器、依赖和脚本，核对 `$dest\builds\<区服>` 内两个包的摘要与 `frozen/*.sealed.json` 一致。将该 `builds\<区服>` 目录作为 `-input` 交给[基础包签名工具](../packfeed/README.md)。签名授权的是资源和运行库这一对文件。
3. 每组区服、游戏版本和客户端版本单独从 `r1` 计数。后续修订提供上一份已签名清单，连续递增。游戏 `2.3.0`、客户端 `2.0.0` 的原包已有内嵌 `r1`。本地导入、在线分片模拟及安装还原验收通过后，再安排分发。
4. 获准上线后，先校验线上所有分片，再放置对应的 `packages/base-<cn或jp>-<游戏版本>-<客户端版本>-rN.json`。保留历史编号。无需改动 `toolbox/latest.json` 或旧版 `v1/latest.json`。日服资源修正另见[热更说明](JP-HOTFIX.md)。

## 复现 2.3.0

以下命令在仓库根目录用 PowerShell 7 执行。使用 Go 1.27.3、uv 和 Windows x64 CPython 3.12.15。示例读取已准备的 2.3.0 工作集。首次在新环境准备依赖时可去掉 `--offline`。程序不会推送或上传文件。

```powershell
$w = Join-Path $PWD 'build\adaptive-230'
$z = 'E:\tmp\ss-cafe-230-20261222'
$stamp = [DateTime]::UtcNow.ToString('yyyyMMdd-HHmmss')
$specs = Join-Path $w "specs-$stamp"
$dest = Join-Path $w "assembly-$stamp"
$before = Join-Path $w 'observations\20261222-062036-627Z'
$crt = 'C:\Program Files\Microsoft Visual Studio\2022\Community\VC\Redist\MSVC\14.44.35112\x64\Microsoft.VC143.CRT'
$env:PYTHONHASHSEED = '1'
$env:GOMAXPROCS = '2'
$py = @('run', '--offline', '--no-project', '--python', '3.12.15', '--with-requirements', '.\tools\adaptive\requirements.txt', 'python', '-B', '-X', 'utf8', '-u')
foreach ($tag in 'JP','CN') {
    uv @py .\tools\adaptive\index.py $tag "$w\engine" $specs
    if ($LASTEXITCODE) { throw '导出失败' }
}
uv @py .\tools\adaptive\assemble.py --baseline "$z\pre" --engine "$w\engine" --specs $specs --first "$z\build1" --second "$z\build2" --snapshot $before --crt $crt --out $dest
if ($LASTEXITCODE) { throw '制包失败' }
Get-FileHash -Algorithm SHA256 "$dest\frozen\*.zip"
```

上例仅复现历史快照，日服差分为 15，国服为 16。`toolbox_dist.py` 使用 `build/adaptive-230` 和旧版分片记录，仅用于复现历史外层包。新版本使用 `packfeed` 输出，不需要替换工具箱程序或编辑 `jploc/adaptive_parts.json`。

`assemble.py` 检查原件及两套产物，打包运行库，生成差分合并规则，用包内 Python 跑慢速路径和冲突测试，再编译固定 SHA-256 的安装器。输出 `frozen/*.zip`、同名 `.zip.sha256` 和内部 `.sealed.json`。外发文件是各服 ZIP 及其校验值，内部记录只供维护者使用。只认可最早封存并完成复验的原包。构建复验必须使用新目录。

## 合并与回退规则

| 变化 | 处理 |
| --- | --- |
| 当前官方原件与预发原件相同 | 使用已审核的文件。 |
| 官方已提供相同目标 | 对已确认相同的热更文件或美术对象保持原样，不接管官方文件。 |
| 日服语言表或气泡 | 用当前客户端中的中日键值对更新，保留已核验例外。键、占位符、气泡事件或时序冲突则停止。 |
| 日服脚本 | 保留当前共享代码和新成员，只改已审核的剧情文本槽。核对命令结构、语音常量与引用。 |
| 界面图与图标 | 核对依赖、对象、精灵、网格与图集。可合并的混合图按实际变动的 BC7 块处理，保留选区外更新。 |
| 字体绑定 | 只改已核验对象的字体引用。 |
| 安装层新增热更覆盖 | 按区服加载顺序重选目标。缺少官方要求的原件时停止。 |
| 复杂 Live2D、字体包 | 仅当内部成员及依赖完全匹配时接受外层重打包。 |
| 未知结构、目标冲突、其他区服或大版本 | 在写入前停止。必要时重新审核和制包，不能承诺任意未来更新都兼容。 |

正式写入使用 `jploc.Manager` 的原件备份和事务恢复。`-action check` 只生成临时内容，`apply` 安装，`verify` 离线验证，`restore` 离线还原，均需要 `-game` 指向对应目录。命令行没有强制跳过版本核验的选项。

## 验收

1. 运行 `python -B -m unittest discover -s tools/adaptive -p test_baseline.py`、`go test -count=1 ./jploc ./cmd/stella-adaptive ./internal/packfeed ./tools/packfeed` 和仓库常规测试。用空目录解压，独立版的两份内层包和 EXE 必须命中封存记录。工具箱版检查 `adaptive.json` 签名和两个包的摘要。
2. 维护期用数据副本检查完整预检、提前安装拒绝、错误区服、版本不完整、清单篡改、资源包残缺、原件被改。确认错误不会部分写入。
3. 末包到达后只取官方文件，按序还原并逐项核对。用同一封存 ZIP 依次预检、安装、验证、重复安装、还原。逐文件确认官方新内容与元数据得到保留，备份准确，还原前后的原件哈希完全一致。
4. 对比封存时间、更新前后官方清单和 ZIP 的 SHA-256。未观测到的末包不得用模拟数据替代。离线通过不代表已验证真实渲染、音频或登录。
