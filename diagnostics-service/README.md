# 尘沙工具箱故障接收器

本目录只提供两份独立 Worker 与管理端查看工具。仓库、PR 和构建脚本都不会创建资源或部署。客户端普通构建没有接收地址，开关不可用。即使配置了地址也必须由用户单独开启。不要将测试环境连接到发行版。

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

测试在本地 workerd/Miniflare 中运行，包含实际 Go 编码、D1、R2、假 Access 签名密钥、短时票、并发重放、错主人、按 ID 读取五份 JSON、并发删除和到期、旧 JWE 兼容、跨代迁移、撤销、清理与限额。测试密钥在内存中生成并丢弃。替换 Node 或 Go 版本、依赖或模型目录后重新跑上述步骤。

## 隔离部署清单

下面每个步骤都须在有权限的隔离账户中执行，使用专用子域、资源和新的密钥，不能与游戏更新或营地共用凭据。未完成告知和合规复核不能开通真实流量。

1. 在 Cloudflare 控制台创建私有 R2 Standard 桶。保持 r2.dev、公开自定义域、CORS、事件通知、复制、锁和 CDN 全部关闭。按下文将 `r2-lifecycle.json` 合入专用桶的生命周期，核对实际规则、区域和权限。主删除由 Worker 负责，生命周期通常延后执行。不可将其当作到期即物理清除的承诺。
2. 创建独立 D1。仅对新空库通过 D1 Console 执行 `schema.sql`，验证 reports、budget、audit、hardware、hardware_batch、confirmations 和索引。确定 D1 Time Travel 时限和恢复隔离流程，不将恢复后的旧授权直接挂回在线服务。恢复前删除旧票，核对已删与过期对象。D1 禁存明文、IP、密钥、账号或原始授权头。
3. 新报告仅通过 HTTPS 传输，在私有 R2 使用平台静态加密。接收服务和有桶权限的主体能读取报告内容，必须限制账户、绑定及日志权限。新接收器不使用 OWNER_SPKI 或 KID。保留原配置和离线私钥用于历史兼容，不得把私钥放入服务。

4. 在 Zero Trust Access 先建立独立管理域名的 Self-hosted 应用。只允许主人明确指定的 IdP 身份，IdP 强制 MFA，应用会话 15 分钟，默认拒绝其余用户。不得开启 Bypass、共享令牌或 Service Auth 跳过人身验证。记录正确的团队 issuer、应用 AUD 和该身份的 **sub**，禁止仅凭邮箱。管理 Worker 再按签名、时间、issuer、audience 和 sub 校验 Access JWT。不要把任何登录信息放进诊断客户端。限制 Cloudflare 账户成员、可修改部署的人员和 API 令牌。
5. 把 `dist/worker.js` 和 `dist/admin.js` 分别以独立 ES module 入口上传到两个禁用 workers.dev 与预览 URL 的 Worker，可用 Cloudflare 控制台“编辑代码”加载构建结果。兼容日期 `2026-06-01`。不启用自动发布。不将管理路由挂在接收域名，不允许重定向。关闭两个 Worker 的请求日志、自动日志、Tracing、Logpush、Tail、正文捕获及缓存。复核 WAF、Access 和供应商日志对源 IP、身份和地域的处理，不能承诺处理链无 IP。两端均绑定新 D1 为 `DB`，新私有桶为 `REPORTS`。平台桶绑定本身可读写，入口代码不提供读取方法。若需基础设施级拆权，另设最小对象代理，不能把平台绑定描述为只写。

|Worker|运行配置|
|---|---|
|接收|`INGRESS` 仅域名，`RELEASE` 为明确批准的客户端标签，如测试 `v0.0.2`，`ENABLED=no`。绑定原生 Rate Limiting，名 `LIMIT`，专用 namespace，20 次 / 10 秒。配置 Cron `*/5 * * * *`。|
|管理|`ADMIN` 仅管理域名，`ISSUER=https://<团队>.cloudflareaccess.com` 无尾斜杠，`AUD` 为应用 audience，`OWNER_SUB` 用后台 Secret 保存。无解密密钥。|

6. 只允许 HTTPS、固定主机和 POST（唯一例外为接收域的 HEAD /v2/availability），边缘限制请求正文 16 KiB，拒绝 query、非预期路由，管理端强制 Access。为 status/delete 设置独立 WAF 限额，对所有路由做账户预算告警，避免签发挤占删除。关闭跨域。检查未登录、邮箱相同但身份不同、有效其他应用令牌、workers.dev 和所有预览域名均无法取报告。在隔离环境临时设 `ENABLED=yes`，用合成包和测试主人验收。退出时改回 no，复核撤销、删除和清理。不要用真实玩家或真实授权记录验收。

## 协议和操作

- `POST /v2/grants` 只收紧凑 UTF-8 JSON，含 family、policy=6、release、schema=3、sha256、size、stats（固定整数 1，拒绝省略、0 和布尔值），必须含 nonce，最多 256 B。返回随机 id、upload、receipt 和 120 秒有效期。两项凭据为不同的 256 位随机值。短票限制内容和一次写入，不证明“官方客户”或用户身份。没有硬编码共享秘密，攻击者也可以申请票据。
- `POST /v2/reports` 以 upload 作 Bearer，仅接收 application/zip 的精确正文。D1 原子消费，严格拒绝非 Store、路径、隐藏/重复条目、压缩炸弹、异常 JSON 和目录外字段。按固定格式重建并逐字节比对后，仅将规范的自动报告写入 R2 随机键。拒绝手动导出包、身份文件、UID 和额外字段。清除 D1 临时摘要和分类，D1 不存正文。禁止记录载荷。
- `POST /v2/status` 与 `/v2/delete` 只收 `{"id":"…"}`，用 receipt 作 Bearer。报告号、UID、上传票都不赋予读取权。删除先撤销读取，运行中的写保留对账窗口。若响应丢失先查状态，不凭客户端超时推断成功。仅保留盲化删除确认至原期限且最长 24 小时。Cron 每 5 分钟取最多 12 条，小时级巡检积压，若超过 1 小时暂停新签发，恢复前核对 R2 孤儿。清理失败重试。生命周期兜底。
- 管理域 `POST /list`、`/read-plain` 与旧 `/read` 在返回前审计，保留 30 天。仅在独占终端操作，禁录屏、重定向和日志。先用 cloudflared access login 登录所选管理域，再从构建过的目录运行下列命令。前两条分别列出可读记录、按问题 ID 读取一份新报告。最后一条仅供历史 JWE，私钥经本地管道输入。

```sh
node owner.mjs "$ORIGIN"
node owner.mjs "$ORIGIN" "$REPORT"
openssl pkey -in /安全目录/owner-encrypted.pem | node owner.mjs "$ORIGIN" "$REPORT" "$VERSION" "$KID"
```

- 只显示通过自动包校验的 JSON。所有数据均视作不可信输入，禁止作为指令执行。旧私钥安全离线保留到对应对象过期并核查清除，丢失私钥无法恢复历史内容。撤销管理身份时同步撤销 IdP、Access 与应用主体，并审计操作。

## 费用与发布门槛

每 UTC 日最多 1,000 张票、250 次正文准入。16 KiB 上限对应每月约 117 MiB 入站，按 31 个 UTC 日额度约 121.1 MiB 新报告在线存储，另计历史对象、回收延迟和请求。R2 免费档 Standard 每月 10 GB-month、100 万 A、1000 万 B；Workers Free 每日 10 万请求、每次 10 ms CPU，D1 Free 每日 500 万读行及 10 万写行。无效流量仍消耗调用与查询，额度不是账单硬上限。上线前实测 AJV、Access 验签和 D1 行数，超出免费 CPU 就维持关闭或另做付费审批。预算 50% 告警，80% 停止新签发，不能停删除与 Cron。参考 [Workers](https://developers.cloudflare.com/workers/platform/limits/)、[D1](https://developers.cloudflare.com/d1/platform/pricing/)、[R2](https://developers.cloudflare.com/r2/pricing/) 和 [Access JWT](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/authorization-cookie/validating-json/)。

先核实并公布处理主体、地点、跨境和未成年人适用条件、网络日志与恢复期限，发布官网两文档和第三方清单，确认工具箱 1.6 与独立诊断告知的准确对应。远程开放前必须再次审阅。批准后可在发行流水线用 PowerShell 7 执行 `./tools/build-windows.ps1 -Version $ApprovedTag -DiagnosticsOrigin $ReviewedHttpsOrigin -DiagnosticsDisclosure $ReviewedPublicNotice`。接收地址必须是无端口、无路径的 HTTPS 子域名。告知使用不含单双引号的单行公开文字，需包含经审核的服务主体、联系渠道、处理地点和跨境情况，日志和备份详情放在链接的政策中。与本次政策和界面验证匹配的短句为「星塔咖啡厅玩家团队 · hello@stellasora.cafe · 存于亚太地区，可能跨境处理。」参数最多 1500 个 UTF-16 代码单元。两项都是可见的发行参数，禁止填入秘密。严格使用 v 开头正式标签，对应后台 RELEASE。两项缺失时客户端无法开启。修改字段、用途或告知必须同步更新代码内 Policy、协议、服务版本与后台。版本变动不继承旧授权。保留旧接收域名的状态和删除接口，不能将凭证发到其他接收方。

## 1.6 诊断协议与兼容边界

自动包 manifest 的 schema 与 policy 同为 3，仅定义格式。签发协议 policy=6 另行绑定服务器可读取的脱敏报告、授权维护者按问题 ID 主动交给 ChatGPT 协助排障、30 天可读期和永久匿名汇总。没有后台自动转交。旧授权和旧待发内容失效，已发送的旧报告按原期限和格式处理，不迁移、不解密回填、不转给 AI。不增加启动或成功事件。

完成基础协议后，已配置的构建在第一次询问前调用一次 HEAD /v2/availability。服务开启、地址和绑定满足条件且未超限时返回 204 和 Noyabox-Policy=6、Noyabox-Release、Noyabox-Reference=1、Noyabox-Retention-Days=30、Noyabox-Hardware=2、Noyabox-Storage-Format=zip-1 六个响应头。无正文、账号、请求参数或 Cookie。连接会暴露来源 IP，关闭请求日志。它确认当前批准的发布标签和协议，不代表存储或网络一定正常。不匹配、超时或未配置时不开启。拒绝和关闭不会在相同范围的普通更新后重新弹出。设置里可主动再试。上线前必须用隔离环境验证完整存取删除。可用性检查同样占用一次 Worker 调用，计入日请求预算。

- patch.blocked 只处理本地和线上游戏及客户端匹配后，分片缺失或长度错误、清单签名或版本异常造成的实际阻断。两次必须相隔至少 60 秒，恢复清除未达阈值的计数。新修订 404、维护、未选模块和等待发布不触发。
- patch.failure 仅针对重复可定位的文件、备份、清单、选包、合并、写入或复核异常。模块按区服固定顺序，国服和 B 服为秘纹、角色立绘、剧情立绘、卡池封面、图标、动态模型，日服为文本、字体、界面图，后三位为零。selected 和 targets 按低位起算。modules 的每行按候选、缺失、已存在、已提交写入、还原排列。上限 65535。unknown 表示未取得，不据此推断视觉效果。普通成功和恢复只留本机。
- network.pressure 使用工具箱现有业务请求，内存仅保留当前和前四个分钟窗口。两个独立分钟在 30 分钟内分别达到 16 MiB 或 60 次请求，并同时至少 3 次失败、限流或服务端错误，才可发送最后一个异常分钟对应类别。仅启动检查、公告、图片有资格。HTTP 顺序为 2xx、3xx、404、429、其他 4xx、5xx、其他。失败依次为 DNS、连接、超时、其他 IO。缓存依次为命中、未命中、校验异常。接入活动轮播缓存后与壁纸合计。轮播按实际查槽计，首次、到期或换图只记一次未命中，损坏重取记一次未命中并加一次校验异常。共用同一请求的等待方和仅切换展示不重复计数。缓存计数不触发自动上报。字节按读取的响应体累计，速率为单秒读取峰值区间，限速是汇总时的工具箱配置，非整机带宽。未接入的服务不参与，不能推断其他软件的流量。

## 问题 ID 与管理端查询（ref-1）

问题 ID 是 32 个小写十六进制字符。无公开查询路由。授权范围为 `1.6/diagnostics-3/ref-1/30d/hardware-2/zip-1`。旧授权即使使用相同发行版也需重新同意。

- 每次故障产生独立的 32 字节随机数，编码成小写十六进制 nonce。问题 ID 为 UTF-8 字符串 `NoyaBox/issue/v1/` 拼接 nonce 后做 SHA-256 所得小写十六进制的前 32 位。只有已有同意且达到原有门槛时才随签发请求发送 nonce。禁止在 URL、Issue、日志、错误响应或诊断包包含 nonce。签发确认后客户端清除队列中的 nonce，服务器不保存它。客户端核对返回 ID，不符不发正文。
- 公开 ID 不能指定签发结果。缺少 nonce 或旧政策票一律拒绝。D1 通过主键防重，同一 ID 只有未使用的票已过期且正文摘要、长度、类别与版本全部相同时才允许重新签发，其他冲突为 409。已接收报告绝不替换。未达到门槛的重复故障各有独立本地 ID，不能回指另一次报告。
- 仅手动导出可在 manifest 增加 issue_id。自动报告不含编号，D1 保存独立随机对象键的映射。公开问题 ID 不赋予读、查状态或删除权限。不得向 Issue 发帖人返回任何报告、私有信息或代为删除。

管理域仅限 Access 鉴别的指定维护者。由已授权后端发送请求，不接受带 Origin 的浏览器跨域直连，不在 URL 传编号。示例使用合成 ID。

```http
POST /read-plain HTTP/1.1
Content-Type: application/json

{"id":"0123456789abcdef0123456789abcdef"}
```

成功返回 200、`Content-Type: application/zip`、`Cache-Control: private, no-store`。只接受上例的紧凑 JSON，拒绝多余字段。应用层身份失败 403，身份通过但参数错误 400。未接收、删除中、已过期、历史加密包与校验失败均为 404。Access 边缘可先要求登录。审计记录只有操作、时间、受限引用与期限。绝不记录正文或凭据。

### 私有读取契约 zip-1

- 接收和管理分域。CLI 必须独立 Access 身份和指定 owner sub。其他内部服务使用各自的授权边界，不能复用用户 JWT、绕过 Access 或开放 R2。按需读取必须先授权、先审计。不得提供按时间、部分 ID、任意键批量转交的接口。
- 精确匹配 id，state='ready'，整数 expires=purge，Unix 秒满足 now < expires ≤ now+2592000。新键严格匹配 `^v5/[0-9a-f]{48}$`。对象类型 application/zip，512–16384 字节。只从私有绑定读取，完整验证后再次核对相同 id、key、expires、状态和当前时间。任何一步失败不返回内容。禁止缓存。
- Store ZIP 固定顺序 `manifest.json`、`fault.json`、`system.json`、`launcher.json`、`timeline.json`，分别上限 1024、4096、4096、1024、8192 字节，kind=auto，schema=policy=3。使用 `generate.mjs` 生成 `schema.json` 校验器，硬件目录在 `../internal/diagnostics/models.json`。调用 `zip.js` 的 `verifyStored(Uint8Array)` 取得以这五个文件名为键的完整对象，禁止宽松解压、丢字段后重试或仅凭文件名信任内容。合成契约样本见 test.mjs。
- `POST /list` 仍用 {}，仅返回 id、expires 数组。`POST /read` 仍收单个 id，仅历史 48 位小写十六进制键或 v4/ 加该键，返回 application/jose。历史 JWE 头 schema=2，校验 id、kid、expires 后本地解密。新旧读取接口互不降级。仅提交端持独立回执可查状态和删除。

## 1.6 迁移、保留和删除

1. 暂停签发，保留原域名的回执查询、删除和定时清理。新空库只执行 `schema.sql`。已有 1.4 或 1.5 表结构无需 D1 改动，仅增加 v5/ 生命周期，并同步私有读取服务。仅从尚无聚合表的 1.3 升级时执行一次 `upgrade-v4.sql`，先在隔离副本核对新增表及索引。迁移不改 reports，不回填、不读取旧包生成统计。旧签发和未用上传凭据不会被新接收器接受。上线前同步更新管理与接收 Worker。回退时先关闭新签发，保留兼容全部三代的管理、删除和清理代码。
2. 按 [Cloudflare 生命周期规则](https://developers.cloudflare.com/r2/buckets/object-lifecycles/) 将本目录 `r2-lifecycle.json` 的规则合入专用桶。先读取现有规则，保留无关规则及未完成分片清理。旧的全桶 7 天到期需与新规则同时替换，避免覆盖新前缀。旧键首位为 0–9 或 a–f，分别 604800 秒。保留 `v4/` 的 2592000 秒规则，仅追加 `v5/` 的 2592000 秒规则，绝不重写旧对象。确认无前缀冲突，读回比对，拒绝未知键格式。禁止直接覆盖共享桶规则。
3. 接收时将绝对截止秒写入 D1 expires 和 purge。上传、重试、读取、检查状态和迁移均不延长截止。等于截止秒即不可读。列表上限 8000，覆盖 31 个 UTC 日额度的 7750 份。到期前仍可凭独立回执删除。先停止读取，Cron 对账、删除并复查 R2，随后移除报告行和审计引用。仅保留不可按问题 ID 查询的删除确认摘要。物理回收、平台恢复窗口可能滞后，隔离恢复时不得重新开放已删除或过期数据。及时巡检定时任务、积压和孤儿对象。
4. 发布 1.6 时不得继承旧同意。关闭、拒绝或跳过仍保持关闭。已参与者须重新授权一次。开启诊断遥测同时同意排障、授权维护者按需将单份报告交给 ChatGPT 和匿名汇总，接受基础协议不构成此项授权。仅新授权可签发 `policy:6, stats:1` 的短票，旧版只同意排障的授权与未用票不能升级。独立许可与 DPAPI 状态都绑定用途、告知、接收方和发行版。关闭诊断遥测将取消待发队列，停止后续上报和统计。撤回上报不会代替删除已接收报告，已发出的请求可能送达。新回执以服务器确认期限为准，考虑最多 24 小时待发，受保护索引及回执最迟在故障后 31 天丢弃，原 7 天报告的回执仍按原上限 8 天。普通本地日志及每周限额仍是 7 天。
5. 隔离环境先测 HEAD、旧授权拒绝和新授权签发、合成上传、私有读取、回执删除、定时清理及下方接口。任何一步失败都不可切换正式接收。即使服务开启，匿名客户端的选择仅是声明，无法验证真人身份或排除合成样本。禁止用统计推断真实市场份额。

### 已建库的清理索引

新库的 `schema.sql` 已包含 `reports_state_purge`。已有库完成上述表迁移后，先在隔离副本验证，再单独执行 `upgrade-purge-index.sql`，可重复执行。不要重跑建库脚本。用 `PRAGMA index_info('reports_state_purge')` 核对列顺序为 `state`、`purge`。若同名索引定义不同，先停下核对，`IF NOT EXISTS` 不会替换它。

该索引让定时清理按状态及到期时间定位候选，保留原有 `ready(state,expires)` 处理到期分支。建索引需要扫描存量行，新增报告、状态或清理时间变更及删除也有索引写入成本。选择低峰操作，对比迁移前后 D1 读写行数。无需修改 Worker、回收期限或客户端协议。

## 匿名硬件汇总只读接口 v1

仅合格报告通过白名单且 R2 写入后，D1 同一事务检查单次写入权、累计和转为 ready。只要删除抢先、校验失败、重复消费或事务回滚，就不会有新增计数。授权版本绑定到短票哈希，消费后清除。不另外发送硬件、日常启动或成功事件。无历史重算、设备去重、每人记录或逐报告贡献明细。统计表只保留各维标签、累计数、取整快照及独立的全局批次进度。不存显卡驱动、组合、时间、地址、报告号或账号。既有总数永久保留，撤回或删除报告不会将其减去。D1 运维权限仍能接触内部计数，须关闭查询参数日志、限制备份和管理权限。禁止通过快照差分、还原历史或关联其他表识别个体。

管理域 `POST /hardware`。与 `/list` 相同的 Access JWT、指定主体和审计，只接受 `Content-Type: application/json`、无 Origin、无查询且正文严格为 `{}`。成功为 200 JSON、private/no-store。未授权 403，参数错误 400，旧管理端无此路由时为 404。没有公开或按报告查询接口。Dashboard/MCP 可按需复用此只读调用，不必改变 `/list`、`/read`、JWE 或解密协议。

```json
{"version":1,"unit":"fault_reports","minimum":10,"step":10,"batch":50,"rows":[{"dimension":"gpu","label":"NVIDIA GeForce RTX 4060","count":20}]}
```

- `rows` 可为空。按 gpu、cpu、ram、vram 的顺序，每项最多 20 行。每维按 count 降序、固定 ASCII 标签升序。每份最多为每维贡献一次，未知值跳过。显卡按当前渲染卡或唯一可确定的卡，CPU 仅取系列。内存用 8、16、32、64 GiB 边界，专用显存用 2、4、8、12、16 GiB 边界，左开右闭。标签来自 `hardware.js` 和静态型号白名单。
- 每满 50 份至少有一项可用的参与报告更新一次。单项不足 10 份不显示，其余向下取整到十位。没有精确总数、日期、筛选、个体或交叉维度。仅供指定管理者查看，是否另行公开趣味汇总由维护者决定。公开时仅使用本接口结果并标明「参与统计的故障报告样本，同一设备可能多次贡献，不代表玩家人数」。抑制、分批及舍入降低差分暴露风险，不构成数学匿名保证。
