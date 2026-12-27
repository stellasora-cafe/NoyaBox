# Stella Sora Tracker 数据提取

从本机游戏归档生成 Tracker 的图鉴、卡池和图片。提取器离线读取 ARCX v102 和 Unity AssetBundle。

旅人营地的六服称号、头像和卡面需要单独提取。参见[游戏资料卡素材](PROFILES.md)。

## 安装

在仓库根目录执行。依赖在 Python 3.12 上验证，示例使用 `uv` 把虚拟环境建在临时目录。

```powershell
uv venv --python 3.12 "$env:TEMP/ss-cafe-tracker-extract-venv"
$extractPython = "$env:TEMP/ss-cafe-tracker-extract-venv/Scripts/python.exe"
uv pip install --python $extractPython -r tools/tracker-extract/requirements.txt
```

## 生成数据

```powershell
& $extractPython tools/tracker-extract/extract.py `
  --cn-game 'E:/YostarGames/StellaSora_CN' `
  --jp-arcx 'D:/projects/星塔旅人汉化/backups/2611141941/20261125T100454914558Z-db06ccd5/files/Persistent_Store/Tables/data.arcx'
```

- `--cn-game` 指向国服安装目录，包含 `Persistent_Store/Tables/data.arcx` 和 `Persistent_Store/AssetBundles/icon-*.unity3d`。
- `--jp-arcx` 指向包含原版日文文本的日服 `data.arcx`。已汉化的客户端可使用更新前保留的原始归档。
- 拿到对应客户端的 `data.arcx` 后，加上 `--intl-arcx` 或 `--tw-arcx` 重新运行，即可用英文或繁体中文数据刷新对应服务器。省略某个参数时，该服使用国服数据，两个 JSON 都会标记 `"fallback_lang": "cn"`。
- `--out-data` 和 `--out-assets` 分别指定数据和图片输出目录，默认写到仓库的 `tracker/data` 和 `tracker/assets`。可用 `--skip-portraits` 只刷新 JSON。

## 发布静态资源

在提取命令末尾加上 `--publish-dir ./build/tracker-publish`，即可同时生成以下目录。上传目标为 `assets-nova-cn.stellasora.cafe` 所绑定的桶，其中 `tracker/` 对应发布目录的内容。

```text
tracker/{cn,jp,intl,tw}/catalog.json
tracker/{cn,jp,intl,tw}/banners.json
tracker/assets/{travelers,discs,emblems,rewards}/<id>.png
toolbox/latest.json
```

配置好 rclone 的 R2 remote 后，可用 `rclone copy ./build/tracker-publish r2:<桶名>/tracker` 上传整份资源。可选的 `toolbox/latest.json` 随工具箱发版单独上传，内容示例为 `{"tag_name":"v1.2.3"}`。资源目录需支持 HTTPS 访问。工具箱直接使用配置的资源域名，使用 `tracker.stellasora.cafe` 时请将资源地址指向该域实际部署的目录。

## 导出规则

图鉴包括当前客户端中可见且可用的旅人和秘纹。每服卡池取同服归档里的名称、类型和开放日期，`fetched_at` 记录生成时间（UTC+8）。旅人和秘纹常驻池留空日期和 UP。新手池 `5` 的七位五星旅人同权，单值 `up` 沿用苍兰（ID `125`），名称随语言本地化。周年池 `1001` 的单值 UP 留空。

提取器按卡池页签图标所在列识别 2.3 和旧版表结构。双 UP 卡池用 `up` 和 `secondary_up` 分别记录主、副 UP，抽到副 UP 后主 UP 保底继续累计。带自选奖励的卡池另有 `choice_reward`，含道具编号 `id` 和名称 `name`。招募记录在该期旅人池达到 120 抽时显示自选包，实际选择的旅人无法从抽卡记录推断。

图片从国服包提取全部图鉴旅人、五星秘纹、纹章和卡池自选包，最长边上限 160 px。RGBA PNG 超过 25 KiB 时尝试 256 色索引 PNG，并保留较小的版本。每次提取会覆盖同名输出。
