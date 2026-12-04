# 招募档案离线基准

这组测试数据记录了旧引擎的离线输出，供原生 Go 引擎做兼容性比对。账号、抽卡记录和缓存均为合成数据。历史版本、逐条请求、磁盘树和 CSV 摘要见 [manifest.json](manifest.json)。

## 输入和预期结果

| 输入或请求 | 预期文件与覆盖范围 |
| --- | --- |
| `input/accounts.json`、`input/10000001.json`、`input/10000002.json`、`input/accounts/default/stellasora_gacha_archive.json` | `expected/responses.json` 记录三个账号的 `app.state`、两次切号任务和匿名档查询。`expected/accounts.json` 是切换至匿名账号后的索引。 |
| `input/10000001.json`、`input/official_banners_cn.json`、`input/server.json` | 旅人限时池 10901 同秒十连先歪后 UP，窗内正好 120 抽，窗口首秒和末秒计入，窗前一秒和窗口终点排除。10902 窗内 240 抽仍只有一个井奖励，并覆盖 UP 名称空格与括号归一化。10903 窗内 119 抽、含窗外记录共 121 抽，结果没有井奖励。 |
| 同一份主账号归档 | 秘纹限时两池跨池累计五星间隔，包含 `214xxx` 五星和只含低星的组。秘纹限时均值 2.25 按 Python 舍入为 2.2。旅人和秘纹常驻均无五星，均值为 `null`，保底分别为 3 和 2。GID 1001 在活动统计贡献 3 抽、2 个五星，账号总计 500 抽、72 个五星。 |
| `input/10000001_roster.json`、`input/10000001_affinity.json` | `primary.home`、`primary.roster`、`primary.affinity` 覆盖两套纹章、头像排序、好感比例重算和最近四个真实五星。`second.*` 覆盖首页按账号显示缓存，角色页返回空列表，好感度页回退到有缓存的账号。 |
| `records.query` | `five.*` 覆盖默认和升序、活动筛选、按池名保留全部匹配池条目、按物品名筛选条目、60 条截断以及截断前的 `entriesTotal`。10902 池名搜索共 65 条，物品名搜索共 63 条。`all.*` 覆盖同秒十连的展示顺序、跨秘纹池间隔，以及第 999 页钳到第 8 页且返回 2 条五星。 |
| `records.export`、`records.share` | `expected/export/stellasora_gacha.{json,csv}` 是引擎导出的文件，包含按原顺序排列的 `Ids` 和缺省、布尔、空值、数字、带逗号与引号的 `NextPackage`。`expected/share/10000001.json` 是分享任务写回的主档。任务应答、终态事件和结果事件位于 `expected/responses.json`。 |
| `input/calendar/index.json`、清单中的 `calendarCovers` | `calendar` 覆盖旧 VP8 WebP、无损 VP8L WebP、无效封面名、过期活动过滤、近似开始时间、详情 URL 重建和离线过期缓存。 |

## 重放

在仓库根目录执行 `go test ./tracker`。测试会将 `input/` 复制到独立的临时目录，让原生 Go 引擎读取这些数据，并与 `expected/` 中的结果比对。日历测试使用固定时钟，并从清单还原封面内容和修改时间。目录内的 Git 属性保留导出文件的原始换行字节。

## 归一化

- 临时输出根路径替换为 `<OUTPUT_DIR>`，路径后缀使用 `/`。导出文件名中的运行时间替换为 `<EXPORT_STAMP>`，保存的两份导出文件使用固定文件名。
- 随机任务 ID 替换为 `<TASK_ID:请求ID>`，在任务应答、事件和后续 `app.state` 中复用同一个值。任务的 `startedAt`、`finishedAt`、日志 `time` 使用 `<RUN_LOCAL_TIME>`，分享档生成的 `updatedAt` 使用 `<RUN_UTC_TIME>`。
- `responses.json` 按请求组织应答及任务终态、结果和变更事件，排除执行过程中的任务进度快照。合成输入日期、抽卡时间、缓存时间、封面 mtime、JSON 值类型、数组顺序和舍入结果保留。导出 JSON、CSV 和最终账号索引直接复制引擎文件的原始字节。
