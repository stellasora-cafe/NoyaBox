# 尘沙工具箱 · NoyaBox · セイナの道具箱

尘沙工具箱是《星塔旅人》Windows 国服和日服的独立原生工具箱。可自动识别常见安装目录，也可手动导入已有安装。

- 从悠星主备 CDN 安装、更新和修复游戏，支持断点续传、下载限速和文件校验。
- 国服增量更新保留官方内容未变、仍存在的手动资源补丁（`xtlr_Data/StreamingAssets` 下的资源和 `xtlr_Data` 下的 `.unity3d`，不含 EXE、DLL、SYS）。这些资源意外损坏时请手动修复。日服更新和两服手动修复均复核完整基础包。维护前仍会先还原工具箱管理且备份有效的补丁。
- 提供启动校验选项、桌面快捷方式、卸载和本地诊断导出。卸载已安装的游戏会删除清单内的文件和当前 Windows 用户的游戏设置，保留清单外的文件。
- 新安装的游戏下载暂停后，可在首页「更多操作 → 卸载游戏」或设置「游戏与下载」里清除未完成的下载。只清理与清单匹配的游戏文件和临时分片，保留登录信息、游戏设置和其他文件。旧版未保存下载清单时，需要联网核对官方清单。
- 从悠星加载活动、公告和壁纸，已校验的壁纸可离线使用。
- 内置原生 Go 招募档案引擎，支持本地账号、招募记录导入导出、卡池统计、旅人图鉴和活动日历。

## 启动和切换游戏

首次使用时，选择「下载游戏」安装新客户端，或用「导入已有游戏」选择包含游戏配置和清单的目录。下载页把官服和 B 服归在国服下。目前支持国服官服和日服，其他包体仅预留入口。

首页只显示本机游戏。安装多个客户端后，点击启动卡上的游戏名可以切换，也可以点列表右侧的播放图标直接启动。已运行的客户端会显示「运行中」。在「设置 → 启动器首页」可以选择默认区服、关闭快捷启动按钮或收起资讯。

窗口可以拖动边缘调整大小，也可以最大化。小窗口会自动收起资讯，点击标题栏的铃铛即可查看。按 Esc 退出当前页面。

## 构建和运行

在 Windows 安装 Go 1.27.3 或更新版本。普通版和开发版均使用 `go build` 直接生成单个 EXE，招募档案引擎、游戏表和头像随程序嵌入。构建和运行均无需 Python。从仓库根目录执行：

```powershell
go test ./...
$env:CGO_ENABLED = '0'
go build -trimpath -ldflags='-s -w -H=windowsgui' -o build/noyabox.exe ./cmd/noyabox
.\build\noyabox.exe
```

也可用 `go run ./cmd/noyabox` 从源码启动。工具箱使用 MyGo 的原生窗口和系统字体，可直接运行 EXE。安装、更新和在线内容需要连接悠星服务。

普通版首次使用时默认将设置、招募档案、诊断和壁纸缓存保存在 `%APPDATA%\noyabox`。可用 `--data-dir <目录>` 指定数据目录。再次启动会聚焦已打开的工具箱窗口。

国服和日服共用内置的 Go CRC64 校验。安装时逐文件下载并回读校验，成功后才替换目标文件。普通版和开发版均可单独分发 EXE。

### 从星塔工具箱升级

先退出旧版，再打开 `noyabox.exe`。如果只有旧目录 `%APPDATA%\ss-cafe-tool`，普通版会继续使用它，不会移动或复制文件。两个目录都存在时优先使用 `%APPDATA%\noyabox`。游戏目录中的未完成操作标记和续传文件沿用原有格式。

旧快捷方式仍指向原来的 EXE。需要改用新版时，在设置中重新创建桌面快捷方式，或在「更多操作」中注册或更新 Steam 快捷方式。

### 单文件开发版

从仓库根目录运行以下命令：

```powershell
$env:CGO_ENABLED = '0'
go build -tags devbuild -trimpath -ldflags='-s -w -H=windowsgui -linkmode=internal' -o build/noyabox-dev-build.exe ./cmd/noyabox
```

分发时只需复制 `noyabox-dev-build.exe`。开发版在左上角显示 `DEV BUILD`。请将 EXE 放在可写目录。开发版默认直接在 EXE 旁保存区服（`stella-launcher-region`）、启动选项和其他配置，招募档案位于同目录的 `tracker` 子目录。快捷方式从其他目录启动也使用同一份配置。普通构建默认关闭开发标记。

## 更新招募档案数据

原生引擎位于 `tracker`，在工具箱进程内运行，直接读取内嵌的图鉴、卡池表和头像。维护这些资源时可用 [数据提取工具](tools/tracker-extract/README.md) 从本机游戏归档离线生成 `tracker/data` 中的游戏表和 `tracker/assets` 中的旅人与秘纹头像及纹章图标，再重新构建 EXE。资源提取工具单独使用 Python。

「账号与设置 → 服务器与偏好 → 同步资源」默认从 `https://assets-nova-cn.stellasora.cafe/tracker` 更新所选区服的 `<区服>/catalog.json`、`<区服>/banners.json`，并从 `assets/travelers/` 和 `assets/discs/` 补齐本地缺少的头像。离线时沿用已缓存和内嵌资源。可用环境变量 `SS_CAFE_TRACKER_DATA_URL` 或招募档案目录中 `server.json` 的 `data_url` 指定静态目录，设为 `off` 可关闭资源联网同步。

同一卡片可开关 Cloudflare 优选 IP、查看当前节点、切换节点和重新测速。工具箱检查更新时先读取同域的 `/toolbox/latest.json`（例如 `{"tag_name":"v1.2.3"}`），镜像不可用时回退 GitHub Releases。当前发布源仍用 `stellasora-cafe/ss-cafe-tool`。镜像与档案同步共用优选开关，汉化与反和谐下载保留各自的开关。

## 代码和许可

Go 模块名为 `github.com/stellasora-cafe/noyabox`。`cmd/noyabox` 管理独立应用的窗口生命周期和数据目录。`toolbox` 包包含原生界面、游戏管理逻辑和测试。`toolbox.Open` 接收调用方提供的上下文、数据目录和主题，也可供其他 Go 应用嵌入。

工具箱源码采用 [MIT 许可证](LICENSE)。在启动器「设置 → 关于」中可以了解星塔咖啡厅（StellaSora Cafe），访问[旅人营地](https://camp.stellasora.cafe/)和[产品文档](https://docs.stellasora.cafe/)。点击「第三方许可」可离线查看[完整声明](THIRD_PARTY_NOTICES)，包括招募档案引擎的来源、Go 依赖和官方游戏素材的归属。
