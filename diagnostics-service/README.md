# 尘沙工具箱故障接收器

本目录只提供两份独立 Worker 与离线查看工具。仓库、PR 和构建脚本都不会创建资源或部署。客户端普通构建没有接收地址，开关不可用。即使配置了地址也必须由用户单独开启。不要将测试环境连接到发行版。

## 本地验收

在仓库根目录使用 Go 1.27.3+、Node 24 和 npm。使用临时目录中的合成包，不导入玩家记录。

```sh
go test -race ./internal/diagnostics
cd diagnostics-service
npm ci
npm run build
npm test
```

`generate.mjs` 用 AJV 在构建时生成独立校验代码，运行时无需动态编译。`schema.json` 描述解开的五个 JSON 对象。最终契约还包括 `zip.js` 的规范编码、字段间约束、实际启用的故障和 `../internal/diagnostics/models.json` 的封闭型号目录。只传静态目录内的完整名称。新增型号时要改客户端和服务端并测试，禁止将未命中原文发回“学习”。自动通道只允许工具箱更新、游戏下载维护、补丁阻断、补丁处理失败和后台网络异常五类。启动与卡顿不进入自动上报。普通导出和带 UID 的账号诊断不能提交到此接口。

测试在本地 workerd/Miniflare 中运行，包含实际 Go 编码、D1、R2、假 Access 签名密钥、短时票、并发重放、错主人、解密、撤销、清理与限额。测试密钥在内存中生成并丢弃。替换 Node 或 Go 版本、依赖或模型目录后重新跑上述步骤。

## 隔离部署清单

下面每个步骤都须在有权限的隔离账户中执行，使用专用子域、资源和新的密钥，不能与游戏更新或营地共用凭据。未完成告知和合规复核不能开通真实流量。

1. 在 Cloudflare 控制台创建私有 R2 Standard 桶。保持 r2.dev、公开自定义域、CORS、事件通知、复制、锁和 CDN 全部关闭。添加覆盖全部对象的 7 天删除生命周期，核对实际规则、区域和权限。主删除由 Worker 负责，生命周期通常延后执行。不可将其当作到期即物理清除的承诺。
2. 创建独立 D1。仅对新空库通过 D1 Console 执行 `schema.sql`，验证 reports、budget、audit 和索引。确定 D1 Time Travel 时限和恢复隔离流程，不将恢复后的旧授权直接挂回在线服务。恢复前删除旧票，核对已删与过期对象。D1 禁存明文、IP、密钥、账号或原始授权头。
3. 在主人独占的离线安全工作区创建 RSA 3072 位或更长密钥，将公钥导出为 SPKI PEM。私钥用强口令保管并离线备份，不进代码目录、Cloudflare、环境变量、CI、日志或工单。按提示交互输入口令，不放在参数中。

```sh
umask 077
openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:3072 -aes-256-cbc -out owner-encrypted.pem
openssl pkey -in owner-encrypted.pem -pubout -out owner-public.pem
```

4. 在 Zero Trust Access 先建立独立管理域名的 Self-hosted 应用。只允许主人明确指定的 IdP 身份，IdP 强制 MFA，应用会话 15 分钟，默认拒绝其余用户。不得开启 Bypass、共享令牌或 Service Auth 跳过人身验证。记录正确的团队 issuer、应用 AUD 和该身份的 **sub**，禁止仅凭邮箱。管理 Worker 再按签名、时间、issuer、audience 和 sub 校验 Access JWT。不要把任何登录信息放进诊断客户端。限制 Cloudflare 账户成员、可修改部署的人员和 API 令牌。
5. 把 `dist/worker.js` 和 `dist/admin.js` 分别以独立 ES module 入口上传到两个禁用 workers.dev 与预览 URL 的 Worker，可用 Cloudflare 控制台“编辑代码”加载构建结果。兼容日期 `2026-06-01`。不启用自动发布。不将管理路由挂在接收域名，不允许重定向。关闭两个 Worker 的请求日志、自动日志、Tracing、Logpush、Tail、正文捕获及缓存。复核 WAF、Access 和供应商日志对源 IP、身份和地域的处理，不能承诺处理链无 IP。两端均绑定新 D1 为 `DB`，新私有桶为 `REPORTS`。平台桶绑定本身可读写，入口代码不提供读取方法，存储只有密文。若需基础设施级拆权，另设最小对象代理，不能把平台绑定描述为只写。

|Worker|运行配置|
|---|---|
|接收|`INGRESS` 仅域名，`RELEASE` 为明确批准的客户端标签，如测试 `v0.0.2`，`OWNER_SPKI` 为多行公钥 PEM，`KID` 为非敏感轮换代号，`ENABLED=no`。绑定原生 Rate Limiting，名 `LIMIT`，专用 namespace，20 次 / 10 秒。配置 Cron `*/5 * * * *`。|
|管理|`ADMIN` 仅管理域名，`ISSUER=https://<团队>.cloudflareaccess.com` 无尾斜杠，`AUD` 为应用 audience，`OWNER_SUB` 用后台 Secret 保存。无解密密钥。|

6. 只允许 HTTPS、固定主机和 POST（唯一例外为接收域的 HEAD /v2/availability），边缘限制请求正文 16 KiB，拒绝 query、非预期路由，管理端强制 Access。为 status/delete 设置独立 WAF 限额，对所有路由做账户预算告警，避免签发挤占删除。关闭跨域。检查未登录、邮箱相同但身份不同、有效其他应用令牌、workers.dev 和所有预览域名均无法取报告。在隔离环境临时设 `ENABLED=yes`，用合成包和测试主人验收。退出时改回 no，复核撤销、删除和清理。不要用真实玩家或真实授权记录验收。

## 协议和操作

- `POST /v2/grants` 只收紧凑 UTF-8 JSON，含 family、policy=3、release、schema=3、sha256、size，新版另含 nonce，最多 256 B。返回随机 id、upload、receipt 和 120 秒有效期。两项凭据为不同的 256 位随机值。短票限制内容和一次写入，不证明“官方客户”或用户身份。没有硬编码共享秘密，攻击者也可以申请票据。
- `POST /v2/reports` 以 upload 作 Bearer，仅接收 application/zip 的精确正文。D1 原子消费，严格拒绝非 Store、路径、隐藏/重复条目、压缩炸弹、异常 JSON 和目录外字段。按固定格式重建比对，原包不落盘。通过后用 jose 的 RSA-OAEP-256 和 A256GCM，随机内容密钥逐包加密，写入随机 R2 键。**Worker 校验阶段能看到明文**。这不防恶意修改接收代码的高权限人员。禁止在平台或 SDK 记录异常载荷。
- `POST /v2/status` 与 `/v2/delete` 只收 `{"id":"…"}`，用 receipt 作 Bearer。报告号、UID、上传票都不赋予读取权。删除先撤销读取，运行中的写保留对账窗口。若响应丢失先查状态，不凭客户端超时推断成功。保留删除确认 24 小时。Cron 每 5 分钟取最多 12 条，小时级巡检积压，若超过 1 小时暂停新签发，恢复前核对 R2 孤儿。清理失败重试。生命周期兜底。
- `POST /list` 与 `/read` 仅在管理域名，分别使用 `{}` 和单个 id。审计先写 D1，保留 30 天。列表只给随机号和到期。请在独占终端操作，禁录屏、重定向和日志。先用 cloudflared access login 登录实际管理域名，再从构建过的本目录运行以下命令。shell 变量只存管理地址、随机编号、公开版本和轮换代号。私钥从管道输入，不落明文文件。

```sh
node owner.mjs "$ORIGIN"
openssl pkey -in /安全目录/owner-encrypted.pem | node owner.mjs "$ORIGIN" "$REPORT" "$VERSION" "$KID"
```

- 查看器只显示通过相同格式复核的 JSON。JWE 加密不证明报告真实，禁止执行其中内容。轮换时先暂停新签发，更新公钥及 KID，旧私钥保留至对应对象全部到期并核查清除。丢失私钥无法恢复历史内容。撤销管理身份时同步撤销 IdP、Access 与应用主体，审计此前读取。

## 费用与发布门槛

每 UTC 日最多 1,000 张票、250 次正文准入。16 KiB 上限对应每月约 117 MiB 入站，密文上限 32 KiB 对应滚动 8 个日额度约 63 MiB 在线存储。R2 免费档 Standard 每月 10 GB-month、100 万 A、1000 万 B；Workers Free 每日 10 万请求、每次 10 ms CPU，D1 Free 每日 500 万读行及 10 万写行。无效流量仍消耗调用与查询，额度不是账单硬上限。上线前实测 AJV、RSA、公钥验签和 D1 行数，超出免费 CPU 就维持关闭或另做付费审批。预算 50% 告警，80% 停止新签发，不能停删除与 Cron。参考 [Workers](https://developers.cloudflare.com/workers/platform/limits/)、[D1](https://developers.cloudflare.com/d1/platform/pricing/)、[R2](https://developers.cloudflare.com/r2/pricing/) 和 [Access JWT](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/authorization-cookie/validating-json/)。

先核实并公布处理主体、地点、跨境和未成年人适用条件、网络日志与恢复期限，发布官网两文档和第三方清单，确认工具箱 1.3 与独立诊断告知的准确对应。远程开放前必须再次审阅。批准后可在发行流水线用 PowerShell 7 执行 `./tools/build-windows.ps1 -Version $ApprovedTag -DiagnosticsOrigin $ReviewedHttpsOrigin -DiagnosticsDisclosure $ReviewedPublicNotice`。接收地址必须是无端口、无路径的 HTTPS 子域名。告知使用不含单双引号的单行公开文字，需包含经审核的服务主体、处理地点、日志和补充告知，最多 1500 个 UTF-16 代码单元。两项都是可见的发行参数，禁止填入秘密。严格使用 v 开头正式标签，对应后台 RELEASE。两项缺失时客户端无法开启。修改字段、用途或告知必须同步更新代码内 Policy、协议、服务版本与后台。版本变动不继承旧授权。保留旧接收域名的状态和删除接口，不能将凭证发到其他接收方。

## 1.3 诊断协议与兼容边界

正文 manifest 的 schema 与 policy 同为 3。上传路由继续使用 /v2，签发端只批准新范围，旧授权和旧待发内容失效。管理域 POST /list 仍收 {}，返回随机 id 与 expires 的数组。POST /read 收单个 id，返回 application/jose 密文。JWE 头的 schema 仍为 2，沿用 RSA-OAEP-256、A256GCM、kid、id 和 expires。管理员不持有解密私钥，没有凭编号删除接口。删除由提交端持有独立回执，按原 POST /v2/delete 执行。若需离线阅读历史合成 v2 包，请用对应版本的离线校验器，不能降级新入口的校验。

完成基础协议后，已配置的构建在第一次询问前调用一次 HEAD /v2/availability。服务开启、地址和绑定满足条件且未超限时返回 204 和 Noyabox-Policy、Noyabox-Release、Noyabox-Reference 三个响应头。无正文、账号、请求参数或 Cookie。连接会暴露来源 IP，关闭请求日志。它只确认当前批准的发布标签，不代表存储或网络一定正常。不匹配、超时或未配置时不开启。拒绝和关闭不会在相同范围的普通更新后重新弹出。设置里可主动再试。上线前必须用隔离环境验证完整存取删除。可用性检查同样占用一次 Worker 调用，计入日请求预算。

- patch.blocked 只处理本地和线上游戏及客户端匹配后，分片缺失或长度错误、清单签名或版本异常造成的实际阻断。两次必须相隔至少 60 秒，恢复清除未达阈值的计数。新修订 404、维护、未选模块和等待发布不触发。
- patch.failure 仅针对重复可定位的文件、备份、清单、选包、合并、写入或复核异常。模块按区服固定顺序，国服和 B 服为秘纹、角色立绘、剧情立绘、卡池封面、图标、动态模型，日服为文本、字体、界面图，后三位为零。selected 和 targets 按低位起算。modules 的每行按候选、缺失、已存在、已提交写入、还原排列。上限 65535。unknown 表示未取得，不据此推断视觉效果。普通成功和恢复只留本机。
- network.pressure 使用工具箱现有业务请求，内存仅保留当前和前四个分钟窗口。两个独立分钟在 30 分钟内分别达到 16 MiB 或 60 次请求，并同时至少 3 次失败、限流或服务端错误，才可发送最后一个异常分钟对应类别。仅启动检查、公告、图片有资格。HTTP 顺序为 2xx、3xx、404、429、其他 4xx、5xx、其他。失败依次为 DNS、连接、超时、其他 IO。缓存依次为命中、未命中、校验异常。接入活动轮播缓存后与壁纸合计。轮播按实际查槽计，首次、到期或换图只记一次未命中，损坏重取记一次未命中并加一次校验异常。共用同一请求的等待方和仅切换展示不重复计数。缓存计数不触发自动上报。字节按读取的响应体累计，速率为单秒读取峰值区间，限速是汇总时的工具箱配置，非整机带宽。未接入的服务不参与，不能推断其他软件的流量。

## 问题 ID 与管理端查询（ref-1）

玩家复制的问题 ID 就是原有报告 id，格式为 32 个小写十六进制字符。没有另一个查询表、公开查询路由或 D1 迁移。先升级接收 Worker，再开放匹配的发行版。新版要求 HEAD 返回 `Noyabox-Reference: 1`、`Noyabox-Policy: 3` 和匹配的标签。工具箱告知 1.3 和授权范围 `1.3/diagnostics-3/ref-1` 不继承旧同意。

- 每次故障产生独立的 32 字节随机数，编码成小写十六进制 nonce。问题 ID 为 UTF-8 字符串 `NoyaBox/issue/v1/` 拼接 nonce 后做 SHA-256 所得小写十六进制的前 32 位。只有已有同意且达到原有门槛时才随签发请求发送 nonce。禁止在 URL、Issue、日志、错误响应或诊断包包含 nonce。签发确认后客户端清除队列中的 nonce，服务器不保存它。客户端核对返回 ID，不符不发正文。
- 公开 ID 不能指定签发结果。旧客户端未带 nonce 时仍用服务器随机 ID。D1 通过主键防重，同一 ID 只有未使用的票已过期且正文摘要、长度、类别与版本全部相同时才允许重新签发，其他冲突为 409。已接收报告绝不替换。未达到门槛的重复故障各有独立本地 ID，不能回指另一次报告。
- 本地手动 ZIP 在 manifest 增加可选 `issue_id`。自动 ZIP 保留严格 v3 原格式且不增加自由字段，唯一编号位于授权请求、D1 主键和 JWE v2 受保护头的 `id`。`POST /list`、`POST /read`、删除回执与加密契约不变。旧报告无需改写，仪表盘或 MCP 可直接复用下列只读契约。

管理域仅限 Access 鉴别的指定维护者。由已授权后端发送请求，不接受带 Origin 的浏览器跨域直连，不在 URL 传编号。示例使用合成 ID。

```http
POST /read HTTP/1.1
Content-Type: application/json

{"id":"0123456789abcdef0123456789abcdef"}
```

Access 在边缘注入签名身份断言。200 返回 `application/jose` 密文，解密后检查受保护头的 id、kid、expires、schema=2 并复核内层格式。未接收、删除中、已删除或过期均返回 404，未授权返回 403。七天内仅在 ready 且未过期时可读。查询记录仍按原规则审计，R2 对象键独立随机，不对用户公开。公开 Issue 不能证明发帖人身份或报错真实性。禁止按 Issue 请求返还密文、明文、私有元数据或代用户删除。状态与删除仍分别在接收域 `POST /v2/status`、`POST /v2/delete`，必须附独立的 Bearer 回执。
