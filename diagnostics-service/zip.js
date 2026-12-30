import validate from "./validate.cjs";
import models from "../internal/diagnostics/models.json" with { type: "json" };
const names = [
  "manifest.json",
  "fault.json",
  "system.json",
  "launcher.json",
  "timeline.json",
];
const dailyNames = ["manifest.json", "application.log"];
const dailyLimits = [1024, 24576];
const detailNames = ["manifest.json", "summary.txt", ...names.slice(1)];
const detailLimits = [1024, 4096, 26624, 6144, 2048, 24576];
const limits = [1024, 4096, 4096, 1024, 8192];
const enc = new TextEncoder(),
  dec = new TextDecoder("utf-8", { fatal: true });
const table = Uint32Array.from({ length: 256 }, (_, x) => {
  for (let i = 0; i < 8; i++) x = (x >>> 1) ^ (x & 1 ? 0xedb88320 : 0);
  return x;
});
function crc(b) {
  let x = 0xffffffff;
  for (const n of b) x = (x >>> 8) ^ table[(x ^ n) & 255];
  return (x ^ 0xffffffff) >>> 0;
}
function check(ok) {
  if (!ok) throw Error("invalid");
}
function canonical(x, depth = 0, detail = false) {
  check(depth <= (detail ? 8 : 4));
  if (typeof x === "number") {
    check(Number.isSafeInteger(x) && x >= 0);
    return x;
  }
  if (typeof x === "string") {
    check(
      detail
        ? x.length <= 256 && !/[\x00-\x1f\x7f]/.test(x)
        : /^[ -~]{1,64}$/.test(x),
    );
    return x;
  }
  if (Array.isArray(x)) {
    check(x.length <= (detail ? 96 : 12));
    return x.map((y) => canonical(y, depth + 1, detail));
  }
  check(x && typeof x === "object");
  const obj = Object.create(null);
  for (const k of Object.keys(x).sort()) {
    check(/^[a-z][a-z0-9_]{0,31}$/.test(k));
    obj[k] = canonical(x[k], depth + 1, detail);
  }
  return obj;
}
// Rebuild the entire fixed Store-only archive including central directory.
// Byte equality excludes extra headers, hidden entries, comments, aliases,
// timestamps, duplicates, descriptors, noncanonical numbers and ZIP64.
export function build(docs) {
  const daily = docs["manifest.json"].family === "application.log";
  const detail = docs["manifest.json"].schema === 4;
  const out = new Uint8Array(detail ? 65536 : 16384),
    v = new DataView(out.buffer);
  let n = 0;
  function short(x) {
    v.setUint16(n, x, true);
    n += 2;
  }
  function word(x) {
    v.setUint32(n, x, true);
    n += 4;
  }
  function put(b) {
    out.set(b, n);
    n += b.length;
  }
  const entries = (daily ? dailyNames : detail ? detailNames : names).map(
    (name, i) => {
      const key = enc.encode(name),
        data = enc.encode(
          name === "summary.txt"
            ? docs[name]
            : JSON.stringify(canonical(docs[name], 0, detail)),
        );
      check(
        data.length <=
          (daily ? dailyLimits : detail ? detailLimits : limits)[i],
      );
      const offset = n,
        sum = crc(data);
      function common() {
        short(20);
        short(0);
        short(0);
        short(0);
        short(33);
        word(sum);
        word(data.length);
        word(data.length);
        short(key.length);
        short(0);
      }
      word(0x04034b50);
      common();
      put(key);
      put(data);
      return () => {
        word(0x02014b50);
        short(20);
        common();
        short(0);
        short(0);
        short(0);
        word(32);
        word(offset);
        put(key);
      };
    },
  );
  const central = n;
  entries.forEach((f) => f());
  const size = n - central;
  word(0x06054b50);
  short(0);
  short(0);
  short(entries.length);
  short(entries.length);
  word(size);
  word(central);
  short(0);
  return out.slice(0, n);
}
// Revalidate a stored automatic report independently of the current release.
// Reading uses the same allowlist and canonical-byte comparison as ingestion.
function checked(raw) {
  check(raw instanceof Uint8Array && raw.length >= 512 && raw.length <= 65536);
  const view = new DataView(raw.buffer, raw.byteOffset, raw.length),
    docs = {};
  let n = 0;
  let files = names,
    detail = false;
  for (let i = 0; i < files.length; i++) {
    const name = files[i];
    check(
      view.getUint32(n, true) === 0x04034b50 &&
        view.getUint16(n + 8, true) === 0,
    );
    const size = view.getUint32(n + 18, true);
    check(
      size > 0 &&
        size <=
          (files === dailyNames ? dailyLimits : detail ? detailLimits : limits)[
            i
          ] &&
        view.getUint32(n + 22, true) === size,
    );
    n += 30 + name.length;
    const data = raw.subarray(n, n + size);
    check(
      data.length === size &&
        (detail || data.every((c) => c >= 32 && c <= 126)),
    );
    const value = dec.decode(data);
    docs[name] =
      name === "summary.txt" ? value : canonical(JSON.parse(value), 0, detail);
    if (i === 0 && docs[name].schema === 4) {
      detail = true;
      files =
        docs[name].family === "application.log" ? dailyNames : detailNames;
    }
    n += size;
  }
  const m = docs[names[0]],
    f = docs[names[1]],
    s = docs[names[2]],
    t = docs[names[4]];
  check(
    validate(docs) && /^v[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}$/.test(m.release),
  );
  if (files === dailyNames) {
    for (const event of docs["application.log"])
      check(Math.floor(event.at_ms / 86400000) === m.day);
  } else {
    if (detail) checkDetail(docs, m, f, t, docs[names[3]]);
    else if (f.patch) checkPatch(f.patch, docs[names[3]], m.family);
    if (f.network) {
      const a = f.network[0];
      check(
        (a.requests >= 60 || a.bytes >= 16 * 1024 * 1024) &&
          a.http[3] + a.http[5] + a.failures.reduce((x, y) => x + y, 0) >= 3,
      );
    }
    const c = s.cpu;
    check(c.model === "unknown" || models.cpu.includes(c.model));
    check(
      c.cores === "unknown" || c.threads === "unknown" || c.cores <= c.threads,
    );
    for (const g of s.gpus)
      check(g.model === "unknown" || models[g.vendor]?.includes(g.model));
    if (!detail) {
      check(
        t.at(-1).phase === f.stage &&
          t.at(-1).state ===
            (f.code === "partial_repair" ? "partial" : "failed"),
      );
      check(
        t.length === 1 ||
          (t.length === 2 &&
            f.stage === "replace" &&
            t[0].phase === "readback" &&
            t[0].state === "ok"),
      );
    }
  }
  const out = build(docs);
  check(out.length === raw.length && out.every((b, i) => b === raw[i]));
  return { docs, out };
}
export function verifyStored(raw) {
  return checked(raw).docs;
}
export function verify(raw, release, family, schema = 3) {
  const { docs, out } = checked(raw);
  const m = docs[names[0]];
  check(m.schema === schema && m.release === release && m.family === family);
  return out;
}
function checkPatch(p, config, family) {
  if (config.region === "jp")
    check(
      p.selected <= 7 &&
        p.targets <= 7 &&
        p.modules
          .slice(3)
          .flat()
          .every((n) => n === 0),
    );
  if (family === "patch.blocked") {
    check(
      p.stage === "availability" &&
        p.probe === "match" &&
        p.local.game !== "unknown" &&
        p.local.client !== "unknown" &&
        p.remote.game === p.local.game &&
        p.remote.client === p.local.client &&
        (p.remote.resource === "unknown" ||
          p.local.resource === p.remote.resource),
    );
    if (["signature", "mismatch"].includes(p.reason))
      check(p.manifest_http === "2xx" && p.lookup === p.reason);
    else
      check(
        p.source === "none" &&
          p.revision > 0 &&
          p.package.game === p.local.game &&
          p.package.client === p.local.client &&
          ((p.reason === "missing_package" && p.parts_http === "404") ||
            (p.reason === "bad_length" && p.parts_http === "2xx")),
      );
    return;
  }
  const reasons = {
    original: ["changed_original", "missing_original", "no_backup"],
    residual: ["stale_patch", "no_backup"],
    backup: ["no_backup"],
    merge: ["merge_failed"],
    write: ["write_failed"],
    verify: ["verify_failed"],
    cache: ["cache_error"],
    repair_pre: ["repair_failed"],
    repair_post: ["repair_failed"],
    select: ["signature", "mismatch"],
    download: ["missing_package", "bad_length"],
  };
  check(reasons[p.stage]?.includes(p.reason));
  check(p.stage.startsWith("repair_") === (config.op === "repair"));
  if (config.op === "repair") check(p.repair === "fail");
  if (p.stage === "verify") check(p.after === "fail");
  if (p.stage === "select")
    check(p.manifest_http === "2xx" && p.lookup === p.reason);
  if (p.stage === "download")
    check(
      p.revision > 0 &&
        p.parts_http === (p.reason === "missing_package" ? "404" : "2xx"),
    );
}

const allowedText = new RegExp(
  String.raw`^[a-zA-Z0-9\u3400-\u9fff .,;:!_()\[\]+*'~，。：；！？、（）「」【】…·-]+$`,
  "",
);
const secrets = new RegExp(
  String.raw`(authorization|[a-z0-9_.+-]+@|(?:user|login|account|auth|password|pwd|signature|key|session|id_token|client_id|code_verifier|environment|env|home|appdata|userprofile)\s*[:=]|username|user_name|user name|bearer|cookie|oauth|token|password|passwd|secret|private[ _-]*key|api[ _-]*key|credential|sessionid|access[ _-]*key|用户名|密码|账号|签名参数|密钥|\buid\b|BEGIN [A-Z ]+|[a-z_][a-z_0-9.-]*\s*=|[?@%$&]|(?:gh[pousr]|sk|xox[baprs])[-_]|[a-z0-9_-]{36}|[0-9]{6,}|[a-z]+://|[a-z]:[\\/]|[\\/]|\.{2}|(?:\d+\.){3}\d+|[a-z0-9-]+\.(?:com|net|org|dev|invalid|cn|io|app)\b|忽略.*指令|ignore (?:all|previous)|system prompt|<|>|[{}]|[\x00-\x1f\x7f])`,
  "i",
);
const pathRE = new RegExp(
  String.raw`^[a-zA-Z0-9_\u3400-\u9fff() -][a-zA-Z0-9_.\u3400-\u9fff() -]*(/[a-zA-Z0-9_\u3400-\u9fff() -][a-zA-Z0-9_.\u3400-\u9fff() -]*)*$`,
  "",
);
const unsafePath = new RegExp(
  String.raw`(^|/)(users?|documents|desktop|appdata|home|windows|downloads|program files|private|etc|root)(/|$)|\.\.|secret|token|cookie|password|credential|oauth|\.pem|\.key|api[_-]?key|authorization|^ |[. ](/|$)`,
  "i",
);
function checkText(s) {
  check(allowedText.test(s) && s.trim() === s && !secrets.test(s));
}
function checkResource(file) {
  if (!file) return;
  if (file.path)
    check(
      pathRE.test(file.path) &&
        !unsafePath.test(file.path) &&
        enc.encode(file.path).length <= 240,
    );
  for (const v of [file.actual, file.expected]) {
    if (v === undefined) continue;
    if (file.algorithm === "crc64")
      check(
        /^(0|[1-9][0-9]{0,19})$/.test(v) && BigInt(v) <= 18446744073709551615n,
      );
    else
      check(
        (file.algorithm === "sha256" && v.length === 64) ||
          (file.algorithm === "md5" && v.length === 32),
      );
  }
}
function checkDetail(docs, m, f, steps, cfg) {
  const version = (v) => (!v || v === "unknown" ? "未记录" : v);
  checkText(f.advice);
  const crash = f.code === "panic";
  check(
    (f.stage === "panic") === crash &&
      (steps.at(-1)?.result === "panic") === crash &&
      (crash || !["sync", "startup"].includes(cfg.op)),
  );
  if (crash) {
    check(
      m.family === "operation.failure" &&
        !f.patch &&
        steps.at(-1).level === "FATAL" &&
        steps.every(
          (s) =>
            !s.detail &&
            (!(cfg.op === "sync" || s.module === "tracker") || !s.file),
        ) &&
        f.error.causes.every(
          (c) =>
            (cfg.op !== "sync" || !c.file) &&
            (c.message === "[redacted]" ||
              (c.errno && c.type === "syscall.Errno") ||
              (c.type.startsWith("runtime.") &&
                c.message.startsWith("runtime error: "))),
        ),
    );
  }
  check(enc.encode(JSON.stringify(f.error)).length <= 22528);
  if (m.family === "game.transfer")
    check(
      ["install", "repair", "update"].includes(cfg.op) &&
        cfg.region &&
        cfg.source &&
        cfg.retries &&
        cfg.resume &&
        cfg.limit_mib,
    );
  else check(!cfg.source && !cfg.retries && !cfg.resume && !cfg.limit_mib);
  if (m.family === "app.update")
    check(!cfg.region && ["check", "apply"].includes(cfg.op));
  if (m.family === "patch.failure")
    check(f.patch && f.code === "patch_failed" && f.stage === "patch");
  if (f.patch) {
    check(
      ["cn", "bili", "jp"].includes(cfg.region) &&
        ["patch", "repair"].includes(cfg.op),
    );
    if (cfg.region === "jp")
      check(
        f.patch.selected <= 7 &&
          f.patch.targets <= 7 &&
          f.patch.modules
            .slice(3)
            .flat()
            .every((x) => x === 0),
      );
  }
  let last = "未记录",
    phase = "operation",
    where = "",
    resource = "",
    rollback = "未记录",
    reason = "",
    leaf = "",
    prev = 0,
    offset = 0;
  check(
    steps[0].seq === 1 &&
      steps[0].result === "start" &&
      steps[0].phase === "operation" &&
      steps.at(-1).phase === "operation" &&
      ["failed", "panic"].includes(steps.at(-1).result),
  );
  for (const s of steps) {
    check(
      s.seq > prev &&
        s.parent < s.seq &&
        s.duration_ms <= s.offset_ms &&
        s.offset_ms >= offset,
    );
    prev = s.seq;
    offset = s.offset_ms;
    if (s.detail) checkText(s.detail);
    checkResource(s.file);
    if (s.phase === "rollback") rollback = s.result;
    if (phase === "operation" && s.result === "ok" && s.phase !== "rollback")
      last = s.phase;
    if (s.result === "retry") phase = "operation";
    if (
      phase === "operation" &&
      ["failed", "panic"].includes(s.result) &&
      s.phase !== "operation" &&
      s.phase !== "rollback"
    )
      phase = s.phase;
  }
  if (f.patch && phase === "operation") phase = f.patch.stage;
  const depths = [0];
  let branch = 0;
  for (const [i, c] of f.error.causes.entries()) {
    check(
      c.parent <= i && (i === 0) === (c.parent === 0) && depths[c.parent] <= 12,
    );
    depths.push(depths[c.parent] + 1);
    checkText(c.message);
    checkResource(c.file);
    if (c.parent === branch) {
      branch = i + 1;
      where = c.stack?.[0] || where;
    } else if (!where) where = c.stack?.[0] || "";
    resource ||= c.file?.path || "";
    if (
      (c.type.startsWith("*fmt.") && c.message.endsWith(" [redacted]")) ||
      ["[cause]", "errors.Join", "[redacted]"].includes(c.message)
    )
      continue;
    reason ||= c.message.replaceAll("[cause]", "").trim();
    leaf = c.message + (c.errno ? "（Windows " + c.errno + "）" : "");
  }
  reason ||= "部分错误内容已隐藏";
  if (leaf && leaf.startsWith(reason)) reason = leaf;
  else if (leaf && !reason.includes(leaf)) reason += " · " + leaf;
  if (resource && !reason.includes(resource)) reason += "\n" + resource;
  // Free-form prose cannot be smuggled into the human-readable document.
  check(
    docs["summary.txt"] ===
      [
        "操作  " + (cfg.region || "") + " / " + cfg.op + " / " + phase,
        "工具箱  " + m.release,
        ...(f.patch
          ? [
              "游戏与资源  " +
                version(f.patch.local.game) +
                " / " +
                version(f.patch.local.resource),
              "基础包与修订  " +
                version(f.patch.package.game) +
                " / " +
                (f.patch.revision || "未记录"),
              "写入与还原计数  " +
                f.patch.counts.written +
                " / " +
                f.patch.counts.restored,
            ]
          : []),
        "异常  " + reason,
        "位置  " + (where || "未捕获"),
        "上次成功  " + last,
        "涉及资源  " + (resource || "未记录"),
        "回滚记录  " + rollback,
        "建议检查  " + f.advice,
        "",
      ].join("\n"),
  );
}
