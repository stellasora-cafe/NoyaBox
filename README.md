<p align="center">
  <img src="toolbox/noyabox.png" width="112" alt="尘沙工具箱图标">
</p>

<h1 align="center">尘沙工具箱 · NoyaBox</h1>

<p align="center">
  《星塔旅人》的 Windows 工具箱，由星塔咖啡厅的玩家制作。<br>
  <strong>国服官服 · B 服 · 台服 · 日服 · 国际服 · 韩服</strong>
</p>

<p align="center">
  <a href="https://www.stellasora.cafe/noyabox/"><strong>下载 Windows 版</strong></a>　·　
  <a href="https://github.com/stellasora-cafe/NoyaBox/releases">版本记录与下载</a>　·　
  <a href="https://docs.stellasora.cafe/noyabox/">使用文档</a>　·　
  <a href="https://camp.stellasora.cafe/">旅人营地</a>　·　
  <a href="CONTRIBUTING.md">贡献手册</a>
</p>

![尘沙工具箱首页，可切换区服、启动游戏和查看活动资讯](docs/images/launcher.png)

今天想在国服收菜，顺便给日服下个更新？打开尘沙工具箱就能边玩边下。等下载的工夫，还能翻翻上次出金用了多少抽。

## 第一次打开

1. **选一种下载。** 想从开始菜单打开，就选文件名带 `Setup` 的安装版。想直接运行，选单文件版。两种都能用同一份本机档案。
2. **找到游戏。** 阅读并同意工具箱协议后，工具箱会自动查找一次已安装的游戏。没找到就点「导入已有游戏」，选中游戏所在的文件夹。还没安装的话，点「下载游戏」选择区服。官服和 B 服都在「国服」下。
3. **选服出发。** 点击首页启动卡上的游戏名切换区服。下载可以暂停、续传和限速，更新一个服时也能玩另一个服。「更多操作」里还能创建桌面和 Steam 快捷方式。

> [!TIP]
> 从「星塔工具箱」升级？先从系统托盘退出旧版，再打开新版。想继续用原来的设置、游戏路径和抽卡档案，请选 **「迁移档案」**。校验并保存成功后，工具箱会删除旧档案目录。选 **「使用全新档案」** 会保留旧文件，以后不再询问。

## 看看这次抽得怎么样

在游戏里打开 **招募 → 保底详情 → 招募记录**。从左上角依次切换旅人常驻、秘纹常驻、秘纹限时和旅人限时，每次等列表显示后再切换。

- **本机记录**　回到「游戏工具」，选中游戏进程，点「抓取记录」。可以按卡池查看抽数、保底进度和五星记录，也能在「数据管理」里导入、导出。
- **旅人营地**　在「设置 → 旅人营地」连接账号，核对区服、昵称和 UID 后确认绑定。此后工具箱会自动同步已加载的抽卡记录、旅人好感度和游戏资料。换台电脑，连接同一营地账号就能找回档案。

在[旅人营地](https://camp.stellasora.cafe/)的个人主页，可以把称号、签名和旅团成员做成一张资料卡。**新卡默认仅自己可见**，想分享哪几项就公开哪几项。多个游戏账号可以分别设置。[查看绑定、分享和解绑说明 →](CAMP.md)

## 常见问题

<details>
<summary><strong>有新版时怎么更新？</strong></summary>

正式版会在后台下载并校验更新。看到「重启更新」时，点一下就能在原位置更新工具箱。也可以从[发布页](https://github.com/stellasora-cafe/NoyaBox/releases)手动下载安装包。

</details>

<details>
<summary><strong>换了游戏目录，怎么重新关联？</strong></summary>

在「下载游戏 → 本机游戏 → 更改位置」选择新目录。每个区服只记住一个位置，更改位置不会移动原文件。也可以点「下载游戏 → 自动检测」重新查找。B 服可选包含 `xtlr.exe` 的 `StellaSora Game` 文件夹或上一级启动器目录。

</details>

<details>
<summary><strong>日服汉化、国服反和谐在哪里？</strong></summary>

切到相应区服，再打开「游戏工具」。日服可用「日服汉化」，国服官服和 B 服可用「国服反和谐」，两个服分别保留设置和备份。更新或修复游戏前，工具箱会先还原它管理且有有效备份的资源。自行修改过的文件请另行备份，修复可能覆盖这些改动。

</details>

<details>
<summary><strong>台服如何显示简体中文？</strong></summary>

在台服选择繁体中文，更新资源后退出游戏。打开「游戏工具 → 台服简体化」，核对目录后点「下载并安装」，也可导入匹配的 `.twp` 文件。界面、剧情与字幕使用国服简体原文，正文使用国服同款字体。登录、配音和定价保持台服原样。

请保留原版备份。从工具箱启动时，发现台服热更会提示先还原原版。直接打开游戏或使用其他启动器时不会检查。手动更新、修复或卸载前，请在同一页点「还原台服原版」。详见[适用版本和还原方法](docs/tw-text.md)。

</details>

<details>
<summary><strong>为什么关掉窗口后工具箱还在运行？</strong></summary>

点 × 会收起到系统托盘，游戏结束后仍会驻留。右键托盘图标可以重新打开窗口或退出工具箱。只在本机查看记录时，可以跳过营地连接。

</details>

<details>
<summary><strong>清除下载、卸载游戏和卸载工具箱有什么区别？</strong></summary>

- **清除未完成的下载**　暂停新游戏的下载后，在「设置 → 游戏与下载」清除。会保留登录信息和游戏设置，再次安装需要重新下载。
- **卸载游戏**　删除所选游戏清单里的文件。国服官服、台服和日服还会清除当前 Windows 用户的对应游戏设置，B 服、国际服和韩服保留设置。
- **卸载工具箱**　在 Windows「已安装的应用」里卸载安装版，游戏、本机档案、设置和备份都会保留。

</details>

## 一起完善工具箱

发现问题？请在 [Issues](https://github.com/stellasora-cafe/NoyaBox/issues) 写下工具箱版本、区服、操作步骤和遇到的情况。「设置 → 本地诊断」可预览并导出本次故障 ZIP，包含系统、硬件和驱动配置，可移除硬件。请勿在公开 Issue 分享整包、UID、凭据或个人路径。保存到本机不会上传。自动故障上报默认关闭。支持上报的版本中，即使未开启自动上报或自动上报已达限额，也可在故障详情中选择「仅上传本次」，预览并确认后发送。收到问题 ID 后可附在反馈中。维护者参阅[隔离验收与停发、删除步骤](diagnostics-service/README.md)。想改文案、修复问题或增加功能，可以从[贡献手册](CONTRIBUTING.md)开始。

工具箱源码采用 [MIT 许可证](LICENSE)。游戏素材和依赖的归属见[第三方声明](THIRD_PARTY_NOTICES)，也可在「设置 → 关于」离线查看。

---

[星塔咖啡厅](https://www.stellasora.cafe/)　·　[工具箱服务条款](https://www.stellasora.cafe/noyabox/terms/)　·　[隐私政策](https://www.stellasora.cafe/noyabox/privacy/)　·　[营地服务条款](https://www.stellasora.cafe/trekker-camp/terms/)　·　[营地隐私政策](https://www.stellasora.cafe/trekker-camp/privacy/)
