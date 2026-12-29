import validate from "./validate.cjs";
import models from "../internal/diagnostics/models.json" with { type: "json" };
const names = [
  "manifest.json",
  "fault.json",
  "system.json",
  "launcher.json",
  "timeline.json",
];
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
function canonical(x, depth = 0) {
  check(depth <= 4);
  if (typeof x === "number") {
    check(Number.isSafeInteger(x) && x >= 0);
    return x;
  }
  if (typeof x === "string") {
    check(/^[ -~]{1,64}$/.test(x));
    return x;
  }
  if (Array.isArray(x)) {
    check(x.length <= 12);
    return x.map((y) => canonical(y, depth + 1));
  }
  check(x && typeof x === "object");
  const obj = Object.create(null);
  for (const k of Object.keys(x).sort()) {
    check(/^[a-z][a-z0-9_]{0,31}$/.test(k));
    obj[k] = canonical(x[k], depth + 1);
  }
  return obj;
}
// Rebuild the entire fixed Store-only archive including central directory.
// Byte equality excludes extra headers, hidden entries, comments, aliases,
// timestamps, duplicates, descriptors, noncanonical numbers and ZIP64.
export function build(docs) {
  const out = new Uint8Array(16384),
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
  const entries = names.map((name, i) => {
    const key = enc.encode(name),
      data = enc.encode(JSON.stringify(canonical(docs[name])));
    check(data.length <= limits[i]);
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
  });
  const central = n;
  entries.forEach((f) => f());
  const size = n - central;
  word(0x06054b50);
  short(0);
  short(0);
  short(5);
  short(5);
  word(size);
  word(central);
  short(0);
  return out.slice(0, n);
}
// Revalidate a stored automatic report independently of the current release.
// Reading uses the same allowlist and canonical-byte comparison as ingestion.
function checked(raw) {
  check(raw instanceof Uint8Array && raw.length >= 512 && raw.length <= 16384);
  const view = new DataView(raw.buffer, raw.byteOffset, raw.length),
    docs = {};
  let n = 0;
  for (const [i, name] of names.entries()) {
    check(
      view.getUint32(n, true) === 0x04034b50 &&
        view.getUint16(n + 8, true) === 0,
    );
    const size = view.getUint32(n + 18, true);
    check(
      size > 0 && size <= limits[i] && view.getUint32(n + 22, true) === size,
    );
    n += 30 + name.length;
    const data = raw.subarray(n, n + size);
    check(data.length === size && data.every((c) => c >= 32 && c <= 126));
    docs[name] = canonical(JSON.parse(dec.decode(data)));
    n += size;
  }
  const m = docs[names[0]],
    f = docs[names[1]],
    s = docs[names[2]],
    t = docs[names[4]];
  check(
    validate(docs) && /^v[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}$/.test(m.release),
  );
  if (f.patch) checkPatch(f.patch, docs[names[3]], m.family);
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
  check(
    t.at(-1).phase === f.stage &&
      t.at(-1).state === (f.code === "partial_repair" ? "partial" : "failed"),
  );
  check(
    t.length === 1 ||
      (t.length === 2 &&
        f.stage === "replace" &&
        t[0].phase === "readback" &&
        t[0].state === "ok"),
  );
  const out = build(docs);
  check(out.length === raw.length && out.every((b, i) => b === raw[i]));
  return { docs, out };
}
export function verifyStored(raw) {
  return checked(raw).docs;
}
export function verify(raw, release, family, onVerified) {
  const { docs, out } = checked(raw);
  const m = docs[names[0]];
  check(m.release === release && m.family === family);
  onVerified?.(docs[names[2]]);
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
