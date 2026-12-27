# 旅人营地游戏资料卡素材

在本地只读检查各服客户端，提取称号、游戏头像、头像框、旅人核心成员卡面和语言索引。使用 [提取器说明](README.md) 中的 Python 3.12 环境。输出到独立的暂存目录，脚本不推送文件，也不修改游戏。

## 提取

从工具箱仓库根目录运行。按实际安装位置调整参数，每个区服目录应包含 `Persistent_Store/ss_win.mani`、`Tables/data.arcx` 和对应的 `AssetBundles`。

```powershell
& $extractPython tools/tracker-extract/profiles.py `
  --cn-game 'E:/YostarGames/StellaSora_CN' `
  --bili-game 'E:/bilibili Game/StellaSora/StellaSora Game' `
  --jp-game 'E:/YostarGames/StellaSora_JP' `
  --intl-game 'E:/YostarGames/StellaSora_EN' `
  --tw-game 'E:/StargazerGames/StellaSora_TW' `
  --kr-game 'E:/YostarGames/StellaSora_KR' `
  --old-titles 'D:/projects/星塔旅人美术资源/完整美术资源/08_图标与头像/独立精灵/icon/honortitle' `
  --out build/camp-profiles

& $extractPython -m unittest discover -s tools/tracker-extract
```

可只指定本次需要更新的区服。缺少资源或现有文件被本地补丁修改时，仅当另一个已指定区服含有同名且内容匹配该服原始清单的文件，才会复用该文件。校验失败或当前配置引用的图片缺失时，脚本报错并保留原有索引。每次正式对比建议使用空暂存目录，避免旧文件混入。

## 结果及验收

- `public/profiles/v1/{region}.json` 记录对应版本的游戏数据映射。`avatars`、`frames` 和 `cards` 分别以头像、头像框、造型 ID 查询。旅人 ID 可查询默认造型。`epithets` 支持前后缀配置和道具 ID。`items`、`banners` 供抽卡和旅人列表查询。
- `titles` 的数字键来自 Honor。第一个槽位用 `long`，其他槽位用 `short`。如有 `levels`，取不高于实际等级的最后一个条目。`starIcons` 保留该等级对应的全部图标及其顺序，可逐项查 `stars`。例如国服 2.3.0 的 112166 在 23 级显示两颗灰心，112156 在 31 级显示五颗绿心。抽查 16602、15603、16202 三张竖卡和 15603 头像。
- `public/profiles/v1/images/` 保留 Unity 精灵原始画布及透明边缘。区域语言包覆盖通用图形。文件名使用 PNG 的 SHA-256 前 24 位，相同图片在所有索引间共用。只让网站加载当前配置引用的图片及称号等级图标。
- `originals/profiles/{region}-{resourceVersion}.json` 留在私有目录。它记录原始包来源、摘要、图片尺寸和缺图明细。指定 `--old-titles` 时，以旧目录的 `honortitle_*.png` 为基线，对比预乘透明度后的像素。报告列出新增、删除、未被配置引用的图片及变化文件的最大通道差异。尺寸变化或图片未导出时差异值为 `null`。不同语言的文字差异也会计入。省略基线时按空目录比较。

验证通过后，按营地的 `ASSETS.md` 和独立私有素材仓的 `AGENTS.md`、`RIGHTS.md` 管理两棵目录和来源记录。更新图片后保留旧版散列文件，先使新图片可用再更新索引。营地主站从 `/client-assets/camp/profiles/v1/` 读取。应用仓库、前端包和镜像均不包含这些图片。
