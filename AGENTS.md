# 尘沙工具箱开发指南

## 仓库结构与边界

- 在仓库根目录使用 Windows、PowerShell 7、Go 1.27.3 或更新版本。先看 `git status -sb`，保留工作区中其他人的改动。
- `cmd/noyabox` 负责入口、单实例、启动参数和主题。根包负责三语名称、数据路径和构建模式。普通版默认使用用户配置目录的 `noyabox`，仅有非空旧目录 `ss-cafe-tool` 时询问迁移或新建。迁移校验并提交成功后清理旧目录，选择新建时保留旧目录。开发版写入 EXE 所在目录。
- `toolbox` 管理原生界面、区服、下载、启动和诊断。`jploc` 处理日服汉化和国服资源补丁。`tracker` 提供招募档案引擎，开发版档案在 EXE 旁的 `tracker` 子目录。
- 测试用临时目录、模拟清单和隔离实例。不要对真实游戏、用户档案或生产资源运行写入、安装、修复、卸载或上传操作。发布和外部推送需要用户明确授权。

## 工具箱发版

每次准备推送 NoyaBox 更新、打版本标签或编写、复核 GitHub Release 时，先按 [`$noyabox-changelog`](.agents/skills/noyabox-changelog/SKILL.md) 核对变更并完成发版检查。客户端和官网共用对应正式 Release 的正文。

## MyGo 工作流

先读 [.agents/skills/mygo-skills/SKILL.md](.agents/skills/mygo-skills/SKILL.md)。版本与两个 CLI 由 `go.mod` 统一锁定。只读取本次任务对应的内置指南。

修改或评审 NoyaBox 原生界面时，按 [前端工作流](.agents/skills/working-on-frontend/SKILL.md) 选择相关的控件、页面导航或启动与下载清单。

```powershell
go list -m github.com/egoist/mygo
go tool mygo skills
go tool mygo skills get maintenance
go tool mygo skills get automation
go tool mygo skills get native-modules
```

- 视图只构建一次。属性绑定信号，派生值用 `ui.NewMemo`，分支用 `ui.Show`，集合用带稳定键的 `ui.For`。只在需要替换的局部使用 `ui.Dynamic`，保持输入框和滚动容器的身份。
- 在主线程事件中修改状态。业务模型变化后通过 `panel.publish` 更新分区信号。切片和映射以新快照发布。绘制函数依赖动画时用效果触发 `Repaint`，避免在绑定和组件构建中写信号。
- 后台 I/O 用 `panel.render`、`Window.Update` 或提前获取的 `Context.Post` 回到主线程。检查窗口、上下文、区服或请求序号，丢弃过期结果。用 `ui.OnCleanup` 释放组件计时器和订阅。
- 升级时先核对固定版本源码和破坏性变更，再预览转换。只在需要时应用 `go tool mygo migrate-ui -write .` 并逐条处理迁移提示，复核同名 API 的行为、样式、动画和窗口生命周期。依赖变更后运行 `go mod tidy`。

```powershell
$m = go list -m -f '{{.Dir}}' github.com/egoist/mygo
Get-Content "$m/ui/doc.go"
Get-Content "$m/docs/ui/migration.md"
go tool mygo migrate-ui .
```

## 验证与构建

先跑受影响的测试。界面回归用 `ui.NewTester` 点击、输入和切换页面，用 `Advance` 推进时钟，检查 `Untracked()` 与 `StaticEffects()`。变更共享状态时在具备 C 编译器的环境额外运行竞态检测。

```powershell
$env:CGO_ENABLED = '0'
go tool mygo vet .
go test ./...
go test -tags devbuild ./...
go build -trimpath -ldflags='-s -w -H=windowsgui' -o build/noyabox.exe ./cmd/noyabox
go build -tags devbuild -trimpath -ldflags='-s -w -H=windowsgui -linkmode=internal' -o build/noyabox-dev-build.exe ./cmd/noyabox
```

## 原生窗口验证

界面改动后运行默认场景，检查输出目录内的 PNG、控件快照和 `stderr.log`。重点核对文字裁剪、选中状态、输入焦点、弹窗遮挡与返回路径。在线公告和壁纸依赖官方服务。

```powershell
./tools/mygo-ui.ps1
./tools/mygo-ui.ps1 -Light
./tools/mygo-ui.ps1 -Migration Copy
./tools/mygo-ui.ps1 -Migration Fresh
```

脚本为每次运行在 `build/noyabox-*` 下构建独立验证版，预设空的国服、日服目录，使用用户临时目录的独立 socket 和会话。普通版与日常开发版均不链接自动化插件。脚本通过 `-tags devbuild,mygo_automation` 链接插件并设置 `MYGO_AUTOMATION` 指定 socket。MyGo 在桌面上链接该插件后即使未指定 socket 也会监听。`-Light` 仅影响自动化实例。脚本退出时关闭会话并回收该实例，保留验证产物。

迁移场景使用 PowerShell 7.4 及以上、`-tags profile_test,mygo_automation` 和仅限验证进程的临时 `APPDATA`。安装器用 `./tools/installer/smoke.ps1` 验证，测试版的文件、快捷方式和当前用户注册表项均按 GUID 隔离。

自定义场景先读取快照，优先用稳定的控件键。操作后用 `--settle` 和 `wait` 检查目标状态，保存截图。

```powershell
./tools/mygo-ui.ps1 -Scenario {
    Invoke-MyGoUI snapshot -i
    Invoke-MyGoButton key=settings
    Invoke-MyGoUI wait key=dismiss
    Save-MyGoScreen settings
    Invoke-MyGoButton key=dismiss
}
```
