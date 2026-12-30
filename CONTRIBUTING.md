# 参与尘沙工具箱开发

感谢你帮忙改进 NoyaBox。第一次参与，可以从补一条复现步骤、修正一处游戏内用词，或给一个已修复的问题补上测试开始。

[玩家指南](README.md) · [本地开发](#本地开发) · [验证改动](#验证改动) · [提交改动](#提交改动) · [维护与兼容](#维护与兼容)

## 报告问题

先到 [Issues](https://github.com/stellasora-cafe/NoyaBox/issues) 搜索相似情况。已有讨论时，补充能帮助复现的差异。一份有用的报告通常包含以下信息。

- **环境**　Windows 版本、工具箱版本、安装版或单文件版、游戏区服。国服请注明官服还是 B 服。
- **过程**　从哪一页开始，依次点了什么，原本期望看到什么，实际停在哪一步。下载问题请说明是首次安装、更新还是修复，是否暂停或换过目录。
- **证据**　优先附最小截图或错误原文。需要更多信息时，可在「设置 → 本地诊断 → 导出诊断」导出文本，检查后再贴相关几行。

公开截图和日志前，请遮住 UID、昵称、个人路径和账号信息。请勿公开授权链接、令牌、完整档案、进程转储、游戏客户端或签名密钥。

## 本地开发

准备 Windows x64、Git、PowerShell 7 和 Go 1.27.3 或更新版本。迁移场景用 PowerShell 7.4 及以上。MyGo 和命令行工具由 [go.mod](go.mod) 锁定。程序和测试均可直接用 Go 构建。只有打安装包时才需要 NSIS 3，离线提取图鉴资源另需 Python 3.12。

已有本地仓库可以跳过前两行。以下命令均在仓库根目录执行。

```powershell
git clone https://github.com/stellasora-cafe/NoyaBox.git
Set-Location NoyaBox
git status -sb
go version
go list -m github.com/egoist/mygo
$env:CGO_ENABLED = '0'
go build -tags devbuild -trimpath -ldflags='-s -w -H=windowsgui -linkmode=internal' -o build/noyabox-dev-build.exe ./cmd/noyabox
```

将开发版放到一个可写的独立目录，双击运行。左上角会显示 `DEV BUILD`。区服选择保存在程序旁的 `stella-launcher-region`，招募档案在同目录下的 `tracker`。普通版会使用当前 Windows 用户的档案。若只想检查窗口或修改安装流程，优先使用下文的隔离脚本。

> [!IMPORTANT]
> 开发版只改变默认数据路径，仍能找到本机的真实游戏。下载、修复、卸载、迁移、账号同步和补丁测试请使用临时目录、模拟清单与测试账号。请勿对真实游戏、玩家档案或生产服务执行测试写入。

### 从哪儿改起

| 想改什么 | 先看这里 |
| --- | --- |
| 产品名称、档案路径、启动参数、单实例 | 根包、[cmd/noyabox](cmd/noyabox)、[迁移逻辑](data_migration.go) |
| 启动器、区服、下载、诊断、窗口和动效 | [toolbox](toolbox) 与[原生界面工作流](.agents/skills/working-on-frontend/SKILL.md) |
| 抽卡记录、好感度、旅人图鉴和活动日历 | [tracker](tracker) |
| 营地授权、绑定、同步、资料卡 | [camp](camp) 与[营地联动说明](CAMP.md) |
| 日服汉化、国服反和谐 | [jploc](jploc)、[自适应补丁](tools/adaptive/README.md) 与[日服热更新](tools/adaptive/JP-HOTFIX.md) |
| 台服简体化 | [适用版本、验收和维护](docs/tw-text.md)、[下载与安装](jploc/tw_download_windows.go) 与[文件清单](jploc/baselines/tw-text.json) |
| 程序图标、Windows 安装和卸载 | [Windows 构建脚本](tools/build-windows.ps1) 与[安装器](tools/installer) |

Go 模块路径为 `github.com/stellasora-cafe/noyabox`。其他 Go 应用可以向 `toolbox.Open` 传入上下文、数据目录和主题来嵌入窗口。[项目开发指南](AGENTS.md) 说明了各模块的边界。

### 原生界面

改页面前，先核对项目锁定的 [MyGo 指南](.agents/skills/mygo-skills/SKILL.md)。用 `go tool mygo skills` 查看目录，按需要运行 `go tool mygo skills get maintenance` 等命令。

- 视图构建一次。用 `ui.NewMemo` 派生状态，用 `ui.Show` 切换分支，列表交给带稳定键的 `ui.For`。尽量让输入框保留焦点和滚动位置。
- 在主线程更新状态。后台任务通过 `panel.render`、`Window.Update` 或预先取得的 `Context.Post` 回到主线程，确认区服、窗口和请求仍有效，再通过 `panel.publish` 发布新快照。
- 为弹窗、页面和收起动作沿用已有过渡。在 `ui.OnCleanup` 中释放计时器和订阅。升级 MyGo 时先核对迁移说明，用 `go tool mygo migrate-ui .` 预览影响。

## 验证改动

先跑涉及的测试。例如修改档案迁移时，先跑第一行。改了 Go 代码，再运行其余检查。

```powershell
go test . ./cmd/noyabox -run 'Migration|MigrateDataDir|LegacyDataDir'
$env:CGO_ENABLED = '0'
go tool mygo vet .
go test ./...
go test -tags devbuild ./...
go build -trimpath -ldflags='-s -w -H=windowsgui' -o build/noyabox.exe ./cmd/noyabox
```

修改并发读写时，在有兼容 C 编译器的独立 PowerShell 会话中设 `$env:CGO_ENABLED = '1'`，对相关包运行 `go test -race`。改依赖后执行 `go mod tidy` 并复核 `go.mod` 和 `go.sum`。只改文档时，请检查链接、截图和步骤与当前界面是否一致。

### 窗口与档案迁移

组件测试可以用 `ui.NewTester` 点击、输入、切换页面，用 `Advance` 推进动画时钟，检查 `Untracked()` 和 `StaticEffects()`。实窗测试按改动选用下列场景。

```powershell
./tools/mygo-ui.ps1
./tools/mygo-ui.ps1 -Light
./tools/mygo-ui.ps1 -Migration Copy
./tools/mygo-ui.ps1 -Migration Fresh
```

脚本在 `build/noyabox-*` 下生成独立程序和模拟游戏目录。迁移场景还会为测试进程设置临时 `APPDATA`。检查输出中的 PNG、控件快照和 `stderr.log`，注意小窗口裁切、焦点、弹窗遮挡、返回路径和动效。公告与壁纸依赖在线服务。`mygo_automation` 只用于隔离验证，不要把链接了自动化插件的程序用于分发。

### 回归检查表

| 改动范围 | 建议至少覆盖 |
| --- | --- |
| 区服与下载 | 首次检测、手动导入、多副本、暂停续传、跨服切换、共享限速。清理后确认无关文件仍在。 |
| 迁移 | 仅有旧档、已有新档、迁移、新建、中途取消、复制期间源文件变动。验证失败时原件仍可用。 |
| 营地 | 首次绑定、同服多账号、跨服同 UID、断网重试、重复同步、解绑后旧队列失效。访客只能看到已公开字段。跨仓测试见[隔离验证和回退](CAMP.md#隔离验证和回退)。 |
| 安装及更新 | 安装、覆盖、卸载、旧快捷方式、两类程序的更新、下载中断和校验失败。保留游戏、设置和用户档案。 |

## 提交改动

1. 从 `main` 创建主题分支，如 `git switch -c fix/resume-download`。把能独立说明和验证的改动放在同一个提交中。
2. 用 `gofmt -w` 格式化本次修改的 Go 文件。检查 `git status -sb` 和 `git diff --check`，按文件暂存后再看 `git diff --cached`。请排除个人数据、临时抓取内容、测试截图和本机构建产物。
3. 标题简短说明用户能感受到的变化，例如「切换区服后保留暂停下载的进度」。涉及旧数据、兼容性或迁移时，在正文说明取舍与回退方法。
4. 向 [NoyaBox](https://github.com/stellasora-cafe/NoyaBox) 提交拉取请求，附上关联问题、改动前后的行为、验证命令和结果。界面改动可附脱敏的浅色、深色截图。请注明尚未验证的场景。

引入依赖与素材前，确认来源和许可，按需更新[第三方声明](THIRD_PARTY_NOTICES)。本仓源码采用 [MIT 许可证](LICENSE)。发布、修改线上配置和上传正式资源由维护者单独安排。

## 维护与兼容

### 用户档案和快捷方式

- 安装版与单文件版默认共用 `%APPDATA%\noyabox`，可用 `--data-dir <目录>` 覆盖。默认路径下，只有新目录不存在且旧目录 `%APPDATA%\ss-cafe-tool` 非空时才询问迁移。已有的新目录即使为空也保留用户选择。
- 「迁移档案」在临时目录复制并校验，提交成功后清理旧目录。授权凭据、协议同意记录、临时会话信息不随档案迁移。校验失败、中途取消、目录连接或源文件变化等边界见[迁移测试](data_migration_test.go)。「使用全新档案」保留旧目录，不再询问。
- 保留原有单实例标识、游戏目录中的未完成操作标记和续传文件格式。再次启动会聚焦当前窗口。旧快捷方式仍指向原 EXE，程序路径改变后应重建桌面和 Steam 快捷方式。兼容旧 Steam 参数时注意核对默认数据目录。
- 快捷方式可使用 `NoyaBox.exe --region=bili --launch-game` 启动游戏。官服、B 服、台服、日服、国际服和韩服依次对应 `cn`、`bili`、`tw`、`jp`、`intl`、`kr`。国际服兼容 `en`。`--launch-protected` 用于官服、B 服与日服启动前检查补丁热更新。

### 游戏下载与修复

首次检测读取官方启动器记录和本机固定磁盘上的常用位置。以后手动检测要保留有效关联和未完成的任务。每服只记录一个安装目录，切换位置前应先暂停该服任务。

- **安装**　按清单逐文件下载，回读校验后再替换目标。常规清单使用 Go CRC64。B 服独立使用哔哩哔哩版本服务、逐文件 MD5 清单和主备下载源，启动前核对渠道与程序数字签名。
- **更新**　国服官服增量更新会保留官方清单中内容未变、仍存在的手工补丁资源。范围是 `xtlr_Data/StreamingAssets` 的资源和 `xtlr_Data` 下的 `.unity3d`，排除 EXE、DLL、SYS。这些文件若已损坏，需要主动修复。其他使用官方清单的区服更新及各服手动修复复核完整基础包。维护前先还原工具箱管理且备份有效的补丁。
- **清理**　暂停首次安装后从「更多操作 → 卸载游戏」进入清理流程。只删除匹配清单的文件和临时分片。旧版缺少本地清单时需联网核对。回归时确认清单外文件、登录信息和游戏设置均保留。

### 游戏补丁与基础包

国服官服与 B 服共用 `CN` 分片和基础包清单，两套安装各自保存补丁状态和原件。日服使用 `JP`，汉化修订跟随对应的资源包。客户端会按区服、游戏版本和客户端版本选包，预载只写入缓存。安装前仍须核对官方清单和本机文件。

制作新版本时，先按[基础包维护指南](tools/adaptive/README.md)审核目标与运行库，再用[独立签名工具](tools/packfeed/README.md)生成分片、清单和离线 ZIP。游戏大版本变化后，只要官方版本查询、目录、模块和合并接口仍兼容，就可以单独更新基础包。签名密钥独立于工具箱更新与[日服热更](tools/adaptive/JP-HOTFIX.md)。请勿将签名凭据放进仓库。

运行 `go test ./internal/packfeed ./tools/packfeed ./jploc ./toolbox` 检查签名与版本选择。若本地已有封存的 2.3.0 运行库，可在独立 PowerShell 会话设置 `$env:NOYABOX_PACK_LAB='1'`，运行 `go test -count=1 -v ./jploc -run TestAdaptiveMajorVersionLab` 验证三服模拟升级、重复安装和还原。

运行 `python -B tools/adaptive/test_baseline.py` 检查维护期和开服后的制包审核。若保留了 `build/adaptive-230/frozen` 中的两份原始 ZIP，设置 `$env:NOYABOX_LEGACY_ZIP_LAB='1'`，运行 `go test -count=1 -v ./jploc -run TestAdaptiveLegacyZipLab`。测试仅导入临时目录，不启动独立安装器。

### 招募图鉴与营地素材

`tracker` 在工具箱进程内运行。按[提取器说明](tools/tracker-extract/README.md)离线生成 `tracker/data` 的游戏表与 `tracker/assets` 的头像、图标，再重新构建 EXE。称号、头像框和旅团成员卡面按[资料卡素材说明](tools/tracker-extract/PROFILES.md)单独核对各服覆盖情况。

「账号与设置 → 服务器与偏好 → 同步资源」默认读取 `https://assets-nova-cn.stellasora.cafe/tracker` 下的 `<区服>/catalog.json`、`<区服>/banners.json`，并从 `assets/travelers/`、`assets/discs/`、`assets/rewards/` 补齐图标。离线时沿用缓存与内嵌资源。可通过环境变量 `SS_CAFE_TRACKER_DATA_URL` 或档案目录 `server.json` 中的 `data_url` 指定测试资源地址。设为 `off` 只会关闭图鉴资源联网同步。图鉴、补丁和工具箱更新直接使用各自的资源域名。

### 构建 Windows 分发包

```powershell
./tools/build-windows.ps1
./tools/installer/build.ps1
./tools/installer/smoke.ps1
```

第一条只构建带图标和版本信息的单文件版。第二条同时生成 `build/NoyaBox-preview.exe` 和 `build/NoyaBox-Setup-preview.exe`，可通过 `-MakeNSIS` 指定 `makensis.exe`。第三条用独立 GUID 和模拟载荷验证文件、快捷方式与当前用户注册表项。安装器默认写入 `%LOCALAPPDATA%\Programs\NoyaBox`。安装目录与卸载项 `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\NoyaBox` 的 `InstallLocation` 应保持一致。

### 工具箱更新兼容

星塔工具箱与 NoyaBox 使用各自的版本序列。NoyaBox 从 `v1.0.0` 独立编号。旧客户端按数字判断新旧，直接把旧更新源切到较小的版本号会让玩家收不到迁移提示。正式发布前请阅读[签名与清单操作说明](tools/updatefeed/README.md)。

- 共用 `https://assets-nova-cn.stellasora.cafe/toolbox/latest.json`。顶层 `tag_name` 固定为 `v2.3.2`，用于旧版迁移。`noyabox.tag_name` 等嵌套字段供新工具箱和官网使用。分别测试两种读取方式。
- 保留历史下载地址和旧客户端会拼接的 `/packages/ss-cafe-tool-<tag>.exe`。新单文件版与安装包分别为 `/packages/NoyaBox-<tag>.exe`、`/packages/NoyaBox-Setup-<tag>.exe`。使用对应版本的完整标签，含 `v` 前缀。
- 正式版后台下载并校验成功后提示「重启更新」。安装版和单文件版均在原位置更新 EXE。手动下载可另选安装包。用临时目录验证两种路径，校验失败时保留原程序。
- 正式构建时给脚本传入 `-Version` 和发布标签。先核对程序内版本、文件名、下载地址和校验值，再更新公开清单。
- 每次发版前按[更新日志清单](.agents/skills/noyabox-changelog/SKILL.md)撰写并预览正文。核对客户端、官网和 [GitHub Releases](https://github.com/stellasora-cafe/NoyaBox/releases) 的正式版本与更新内容一致。
