---
name: working-on-frontend
description: 修改或评审 NoyaBox（尘沙工具箱）的 MyGo 原生界面时使用。覆盖启动器首页、区服与下载、游戏工具、设置、玻璃控件、窗口动效和隔离 UI 回归。
---

# NoyaBox 前端工作流

先看 [项目约定](../../../AGENTS.md) 和 [mygo-skills](../mygo-skills/SKILL.md)，按仓库锁定的 MyGo 版本读取本次需要的指南。下列路径和命令以仓库根目录为准。只读与任务相关的条目。

## 按任务选择

| 你要做什么 | 工作流 |
| --- | --- |
| 改图标、菜单、分段滑块、圆角、悬停或拖动反馈 | [修改交互控件](references/tasks/editing-controls.md) |
| 调首页层级、添加二级页、统一返回、处理小窗口 | [组织页面与导航](references/tasks/editing-pages.md) |
| 改区服切换、启动、取消、安装位置或暂停后清理 | [处理启动与下载状态](references/tasks/launcher-actions.md) |

## 通用知识

- 涉及主题、材质、标题栏或过渡时，查 [视觉与动效](references/knowledge/visual-design.md) 中的现有实现和适用边界。
- 修改前确定能复现的状态，修改后按 [界面验证](references/knowledge/frontend-testing.md) 检查交互、截图和日志。只做评审时，报告复现路径和证据，保持现场不变。

把截图或录屏转成可验证的行为。比如“打开菜单后移开鼠标，圆底消失，菜单仍在，Esc 只关这一层”。先查共用组件和调用点各自画了什么，再确定改动范围。保留已有功能、焦点与快捷键。

**隔离验证。** 使用临时数据目录、模拟清单和独立测试窗口。不要在玩家的游戏目录、登录数据、注册表或真实招募档案上试验。
