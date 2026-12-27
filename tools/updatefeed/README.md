# 生成 Windows 更新清单

在 Windows 上用发布者账号从仓库根目录运行。本工具只在本机准备文件。测试使用临时目录和一次性密钥，可单独运行 `go test ./tools/updatefeed`。

## 首次配置

```powershell
go run ./tools/updatefeed -init
```

工具使用当前 Windows 用户的 DPAPI 保护 Ed25519 种子，存入 `%APPDATA%\StellaSoraCafe\Publisher\noyabox-ed25519.dpapi`。标准输出只有 Base64 公钥。请核对并将公钥填入 [internal/updatefeed/release.go](../../internal/updatefeed/release.go) 的 `publicKey`，再构建客户端。

重复执行只读回已有公钥。密钥损坏或当前用户不能解密时，工具会报错并保留原文件。请妥善保留发布者的 Windows 用户环境，勿提交、上传或随安装包分发密钥文件。已有发布密钥的项目请使用原发布账号。

## 准备发布文件

以下以首版为例。后续使用本次实际标签。先完成构建和验收，再对最终的文件生成清单。

```powershell
$tag = 'v1.0.0'
./tools/installer/build.ps1 -Version $tag
go run ./tools/updatefeed -version $tag
```

输入为 `build/NoyaBox-<tag>.exe` 和 `build/NoyaBox-Setup-<tag>.exe`。工具检查本机密钥与客户端公钥是否一致，在暂存目录计算摘要、签名并验证。成功后一次性生成 `build/updatefeed-<tag>/`。若输出目录已存在，请先核对并移走旧目录，工具不会覆盖。

| 产物 | 用途 |
| --- | --- |
| `packages/NoyaBox-<tag>.exe` | 新版客户端自动更新使用的单文件版 |
| `packages/NoyaBox-Setup-<tag>.exe` | 手动安装包 |
| `packages/ss-cafe-tool-v2.3.2.exe` | 仅首版生成，与首版单文件版相同。后续保留线上旧文件。 |
| `SHA256SUMS` | 各程序的 SHA-256 校验值，路径相对本次输出目录 |
| `toolbox/latest.json` | 顶层 `tag_name` 固定为 `v2.3.2` 供旧版迁移。`noyabox` 内含新版本、两个下载地址、单文件版大小与摘要以及签名。 |

签名覆盖 `Release.Message()` 中规定的字段。安装包的内容摘要单独列在 `SHA256SUMS`。发布前请核对客户端和安装包的实际版本与标签一致。正式分发时先确认所有下载文件可访问且校验通过，再更新 `toolbox/latest.json`。
