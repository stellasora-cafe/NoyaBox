# 生成自适应基础包签名清单

此工具在 Windows 本机处理已审核的基础包。国服官服与 B 服使用同一份 `CN` 清单，日服使用 `JP`。游戏或客户端版本变化时，按[基础包制作流程](../adaptive/README.md)重新构建和验证对应资源与运行库，再生成新清单。命令仅写本地目录。

## 配置签名

首次配置由发布人员在仓库根目录执行一次。

```powershell
go run ./tools/packfeed -init-key
```

命令输出不带填充的 Base64URL 公钥。请核对[清单协议](../../internal/packfeed/release.go)中的 `PublicKey`。密钥由当前 Windows 用户的 DPAPI 保护，保存在 `%APPDATA%\StellaSoraCafe\Publisher\adaptive-ed25519.dpapi`。重复执行会读取已有密钥。请保留发布账号及其 Windows 环境，勿上传、提交或随包分发密钥文件。

基础包密钥独立于工具箱本体和日服汉化热更密钥。其签名授权一对包，包含可执行的运行库。请先审核运行库来源和脚本，再封包。更换公钥需要更新客户端信任的公钥。

## 生成首份清单

`-input` 指向包含 `resources.pack` 和 `runtime.pack` 的目录。下方路径和版本仅为示例，实际值须与输入包内的 `plan.json` 一致。两个版本号分别对应游戏版本和客户端版本，可以不同。

```powershell
go run ./tools/packfeed -region CN -game 3.0.0 -client 2.9.0 -revision 1 -input ./build/assembly/builds/CN -out ./build/cn-300-r1
go run ./tools/packfeed -region JP -game 3.0.0 -client 2.9.0 -revision 1 -input ./build/assembly/builds/JP -out ./build/jp-300-r1
```

工具核对区服、版本、计划、资源内容和运行库结构，从计划读取资源号、官方修订号、显式差分号及清单摘要。差分号可以是 0。输出目录必须尚未存在。工具在临时目录生成文件并验证签名，成功后再移到指定位置。完整输出需要约两份输入包的空间。

| 本地文件 | 用途 |
| --- | --- |
| `packages/base-cn-3.0.0-2.9.0-r1.json` | 国服官服与 B 服签名清单。日服文件以 `base-jp-` 开头。 |
| `packages/<包的 SHA-256>.part0` 等 | 两个包分别以 8 MiB 分片，从 0 编号，末片按实际长度写入。 |
| `StellaSora_CN_Art_v3.0.0_Adaptive.zip` 或 `StellaSora_JP_ZH_v3.0.0_Adaptive.zip` | 工具箱离线导入包。根目录放置同一份签名清单 `adaptive.json` 和两个原始包。 |

添加 `-manifest-only` 可只生成签名清单，仍会读取两个完整输入包并签名。仅在确认分片已完整可用后才分发对应清单。

## 同版本修订

每组区服、游戏版本、客户端版本从 `-revision 1` 开始编号。同组后续版本用 `-previous` 提供上一份签名清单，工具检查签名、目标版本和编号连续性。这个修订号与游戏官方修订号、日服汉化热更编号分别计数。

游戏 2.3.0、客户端 2.0.0 的历史原包已作为第 1 版内嵌。若这组版本需要更换基础包，请从第 2 版开始，`-previous` 使用[国服及 B 服清单](../../jploc/baselines/base-cn-2.3.0-2.0.0-r1.json)或[日服清单](../../jploc/baselines/base-jp-2.3.0-2.0.0-r1.json)。不要重签不同内容的第 1 版。

```powershell
go run ./tools/packfeed -region JP -game 3.0.0 -client 2.9.0 -revision 2 -previous ./build/jp-300-r1/packages/base-jp-3.0.0-2.9.0-r1.json -input ./build/revised/builds/JP -out ./build/jp-300-r2
```

获准上线后，先在对应区服的资源站上传缺失的分片，回读核对每片摘要和完整包摘要，再放置签名清单。保留先前的分片和全部已发布编号，避免客户端逐版查找时中断。签名清单不占用旧版 `v1/latest.json` 或工具箱本体的 `toolbox/latest.json`。

本地测试使用临时目录、示例资源和一次性密钥。

```powershell
go test ./tools/packfeed ./tools/updatefeed
```
