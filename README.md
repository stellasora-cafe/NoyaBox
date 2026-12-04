# 星塔工具箱

《星塔旅人》Windows 国服的独立原生工具箱。可自动识别常见安装目录，也可手动导入已有安装。

- 从悠星主备 CDN 安装、更新和修复游戏，支持断点续传、下载限速和文件校验。
- 增量更新保留官方内容未变化的本地补丁。确认修复后会恢复与清单不符的文件。
- 提供启动校验选项、桌面快捷方式、卸载和本地诊断导出。确认卸载后会删除清单内的文件和当前 Windows 用户的游戏设置，保留清单外的文件。
- 从悠星加载活动、公告和壁纸，已校验的壁纸可离线使用。
- 内置原生 Go 招募档案引擎，支持本地账号、招募记录导入导出、卡池统计、旅人图鉴和活动日历。

## 构建和运行

在 Windows 安装 Go 1.27.3 或更新版本。普通版和开发版均使用 `go build` 直接生成单个 EXE，招募档案引擎、游戏表和头像随程序嵌入。构建和运行均无需 Python。从仓库根目录执行：

```powershell
go test ./...
$env:CGO_ENABLED = '0'
go build -trimpath -ldflags='-s -w -H=windowsgui' -o build/ss-cafe-tool.exe ./cmd/ss-cafe-tool
.\build\ss-cafe-tool.exe
```

也可用 `go run ./cmd/ss-cafe-tool` 从源码启动。工具箱使用 MyGo 的原生窗口和系统字体，可直接运行 EXE。安装、更新和在线内容需要连接悠星服务。

普通版的设置、诊断和壁纸缓存默认保存在 `%APPDATA%\ss-cafe-tool`。可用 `--data-dir <目录>` 指定数据目录。再次启动会聚焦已打开的工具箱窗口。首次启动可从窗口导入原有游戏目录。游戏目录中的未完成操作标记和续传文件沿用原有格式。

### 单文件开发版

从仓库根目录运行以下命令：

```powershell
$env:CGO_ENABLED = '0'
go build -tags devbuild -trimpath -ldflags='-s -w -H=windowsgui -linkmode=internal' -o build/ss-cafe-tool-dev-build.exe ./cmd/ss-cafe-tool
```

分发时只需复制 `ss-cafe-tool-dev-build.exe`。开发版在左上角显示 `DEV BUILD`。请将 EXE 放在可写目录。开发版默认直接在 EXE 旁保存区服（`stella-launcher-region`）、启动选项和其他配置，招募档案位于同目录的 `tracker` 子目录。快捷方式从其他目录启动也使用同一份配置。普通构建默认关闭开发标记。

## 更新招募档案数据

原生引擎位于 `tracker`，在工具箱进程内运行，直接读取内嵌的图鉴、卡池表和头像。维护这些资源时可用 [数据提取工具](tools/tracker-extract/README.md) 从本机游戏归档离线生成 `tracker/data` 中的游戏表和 `tracker/assets` 中的旅人与秘纹头像及纹章图标，再重新构建 EXE。资源提取工具单独使用 Python。

「账号与设置 → 服务器与偏好 → 同步资源」默认从 `https://assets-nova-cn.stellasora.cafe/tracker` 更新所选区服的 `<区服>/catalog.json`、`<区服>/banners.json`，并从 `assets/travelers/` 和 `assets/discs/` 补齐本地缺少的头像。离线时沿用已缓存和内嵌资源。可用环境变量 `SS_CAFE_TRACKER_DATA_URL` 或招募档案目录中 `server.json` 的 `data_url` 指定静态目录，设为 `off` 可关闭资源联网同步。

同一卡片可开关 Cloudflare 优选 IP、查看当前节点、切换节点和重新测速。工具箱检查更新时先读取同域的 `/toolbox/latest.json`（例如 `{"tag_name":"v1.2.3"}`），镜像不可用时回退 GitHub Releases。镜像与档案同步共用优选开关，汉化与反和谐下载保留各自的开关。

## 代码和许可

`cmd/ss-cafe-tool` 管理独立应用的窗口生命周期和数据目录。`toolbox` 包包含原生界面、国服游戏管理逻辑和测试。`toolbox.Open` 接收调用方提供的上下文、数据目录和主题，也可供其他 Go 应用嵌入。

工具箱源码采用 [MIT 许可证](LICENSE)。[第三方许可](THIRD_PARTY_NOTICES) 列出了招募档案引擎的来源、Go 依赖和官方游戏素材的归属。运行程序后，可在「游戏工具 → 账号与设置 → 引擎运行信息 → 第三方许可」查看同一份文本。
