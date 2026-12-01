# 星塔工具箱

《星塔旅人》Windows 国服的独立原生工具箱。可自动识别常见安装目录，也可手动导入已有安装。

- 从悠星主备 CDN 安装、更新和修复游戏，支持断点续传、下载限速和文件校验。
- 增量更新保留官方内容未变化的本地补丁。确认修复后会恢复与清单不符的文件。
- 提供启动校验选项、桌面快捷方式、卸载和本地诊断导出。确认卸载后会删除清单内的文件和当前 Windows 用户的游戏设置，保留清单外的文件。
- 从悠星加载活动、公告和壁纸，已校验的壁纸可离线使用。

## 构建和运行

在 Windows 安装 Go 1.27.3 或更新版本，从仓库根目录执行：

```powershell
go test ./...
go build ./...
go build -ldflags='-H=windowsgui' -o ss-cafe-tool.exe ./cmd/ss-cafe-tool
.\ss-cafe-tool.exe
```

也可用 `go run ./cmd/ss-cafe-tool` 从源码启动。工具箱使用 MyGo 的原生窗口和系统字体，可直接运行 EXE。安装、更新和在线内容需要连接悠星服务。

普通版的设置、诊断和壁纸缓存默认保存在 `%APPDATA%\ss-cafe-tool`。可用 `--data-dir <目录>` 指定数据目录。再次启动会聚焦已打开的工具箱窗口。首次启动可从窗口导入原有游戏目录。游戏目录中的未完成操作标记和续传文件沿用原有格式。

### 单文件开发版

从仓库根目录运行以下命令。第一步准备自包含的招募档案引擎和头像，开发版会将它们嵌入 EXE。

```powershell
.\scripts\build-tracker-engine.ps1
$env:CGO_ENABLED = '0'
go build -tags devbuild -trimpath -ldflags='-s -w -H=windowsgui -linkmode=internal' -o build/ss-cafe-tool-dev-build.exe ./cmd/ss-cafe-tool
```

分发时只需复制 `ss-cafe-tool-dev-build.exe`。开发版在左上角显示 `DEV BUILD`，启动时将内嵌资源解包到 Windows 临时目录，正常退出时清理。请将 EXE 放在可写目录。开发版默认直接在 EXE 旁保存区服（`stella-launcher-region`）、启动选项和其他配置，招募档案位于同目录的 `tracker` 子目录。快捷方式从其他目录启动也使用同一份配置。普通构建默认关闭开发标记。

## 代码和许可

`cmd/ss-cafe-tool` 管理独立应用的窗口生命周期和数据目录。`toolbox` 包包含原生界面、国服游戏管理逻辑和测试。`toolbox.Open` 接收调用方提供的上下文、数据目录和主题，也可供其他 Go 应用嵌入。

工具箱源码采用 [MIT 许可证](LICENSE)。MyGo 和其他 Go 依赖使用各自的许可证。游戏文件和官方图像由悠星提供，适用其各自的许可。
