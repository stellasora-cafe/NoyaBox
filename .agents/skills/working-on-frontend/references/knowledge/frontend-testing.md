# 界面验证

命令从仓库根目录的 PowerShell 7 执行。先跑改动对应的测试，再按 [AGENTS.md](../../../../../AGENTS.md) 做 MyGo 检查、全量测试与原生窗口回归。每次选择能区分故障和正常状态的断言。

## 先复现，再验证结果

| 改动 | 可复用的测试 | 关键观察 |
| --- | --- | --- |
| 图标与标题栏 | `TestNewsButtonOnlyHighlightsOnHover`、`TestTitleBarBlurFollowsPointer`、`TestTitleDragKeepsGlassWithoutTakingPress` | 保持标题栏自身悬停状态一致，对比图标内侧空白像素。拖动及反向过渡没有闪帧。 |
| 弹层与滑块 | `TestMoreMenuAboveDock`、`TestPatchMenuSurvivesBackgroundProbe`、`TestGlassSegmentsDragAndCancel` | 中间帧、外部点击、键盘、刷新、拖动取消和提交次数。 |
| 页面与布局 | `TestSectionReturnKeepsDownloadDraft`、`TestTrackerWorkbenchNavigation`、`TestContinuousCoverMatchesCard` | 返回目标、路径草稿、输入焦点、滚动和裁切。 |
| 安装和启动 | `TestInstalledGameNewLocation`、`TestCardSequenceAndTargets`、`TestLocProtectedLaunchCanceledProbe`、`TestPausedRemovalGuards` | 目录和登录数据边界、点击分流、取消时序与真正错误。 |

```powershell
$env:CGO_ENABLED = '0'
go test ./toolbox -run 'Test(NewsButton|TitleBar|TitleDrag|MoreMenu|GlassSegments|SectionReturn)' -count=1
```

用 `dashboardPanel(t)` 和 `setupInstalledPair` 构造模拟环境。`ui.NewTester` 用 `Click`、`MoveTo`、`Key`、`Resize` 驱动。测动效时设置 `p.animateUI = true`，用 `Frame` 和 `Advance` 采样起点、中途、结束和反向，最终调用 `checkBindings(t, v)`。仅检查最终截图会漏掉没有过渡、焦点丢失或误启动。

## 隔离原生窗口

[tools/mygo-ui.ps1](../../../../../tools/mygo-ui.ps1) 为每次验证生成独立目录、应用标识和自动化会话。普通开发版可读写本机配置，`devbuild` 本身不能保证隔离。保留模拟路径，不传入玩家目录，不执行真实启动或游戏安装。

```powershell
./tools/mygo-ui.ps1
./tools/mygo-ui.ps1 -Light
```

按场景追加验证。`-Installed Empty` 检查首次导入与下载，`Single` 检查单服无下拉，默认 `Pair` 检查双服切换，`All` 检查六服自动检测、切换和补丁入口，`PausedJP` 用模拟分片验证撤销和清理后仍保留 `notes.txt`。`-Compact` 检查最小布局。指定 `-Scenario` 会替换默认操作序列。

首页图标使用 [悬停对照脚本](../../scripts/check-home-hover.ps1)。用普通宽窗，在铃铛、更多和切换游戏之间依次验证。脚本从控件快照计算坐标，不点击游戏启动区域。

```powershell
./.agents/skills/working-on-frontend/scripts/check-home-hover.ps1 -Light
```

1. 在脚本打印的 `build/noyabox-*` 目录里，先对照同名 `.txt` 快照与 PNG，再检查 `stderr.log`。核对提示、可用性、焦点以及真实操作结果。
2. 对照 `idle`、`*-hover`、`*-open` 和 `after`。让指针离开按钮再看展开态。圆底只在悬停时出现，菜单或资讯可独立保持开启。脚本检查可操作性，视觉结果仍要看图。
3. 其他场景先读 `Invoke-MyGoUI snapshot -i`，优先使用稳定的 `key=`。执行后用 `--settle` 和 `wait` 等待目标状态。在线壁纸、公告不可用时单独记录，说明实际验证了哪些状态。
