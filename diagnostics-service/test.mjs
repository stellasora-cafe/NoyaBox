import worker from "./worker.js";
import { channels, cleanupLimit } from "./quota.js";
import { openReport } from "./owner.mjs";
import { Miniflare } from "miniflare";
import { readFileSync, mkdtempSync, rmSync, readdirSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { execFileSync, execFile } from "node:child_process";
import { createServer } from "node:http";
import { promisify } from "node:util";
import { test } from "node:test";
import assert from "node:assert/strict";
import { generateKeyPair, exportJWK, SignJWT, CompactEncrypt } from "jose";
import { sampleValues, contribute } from "./hardware.js";
import { hash, now, random } from "./shared.js";
import { verify, build, verifyStored } from "./zip.js";

const temp = mkdtempSync(join(tmpdir(), "noyabox-"));
const target = join(temp, "fixture.zip");
execFileSync(
  "go",
  [
    "test",
    "-count=1",
    "-run",
    "^TestSynthetic(ZIP|Contract|Extended|Detail|Daily|Crash)$",
    "./internal/diagnostics",
  ],
  {
    cwd: "..",
    env: {
      ...process.env,
      NOYABOX_CONTRACT_DIR: temp,
      NOYABOX_TEST_ZIP: target,
      NOYABOX_DETAIL_ZIP: join(temp, "detail.zip"),
      NOYABOX_CRASH_ZIP: join(temp, "crash.zip"),
      NOYABOX_DAILY_ZIP: join(temp, "daily.zip"),
    },
  },
);
const crash = readFileSync(join(temp, "crash.zip"));
const daily = readFileSync(join(temp, "daily.zip"));
const raw = readFileSync(target),
  detail = readFileSync(join(temp, "detail.zip"));
const cases = readdirSync(temp)
  .filter(
    (name) =>
      name !== "fixture.zip" &&
      name !== "detail.zip" &&
      name !== "daily.zip" &&
      name !== "crash.zip",
  )
  .map((name) => [name, readFileSync(join(temp, name))]);
rmSync(temp, { recursive: true });
const release = "v0.0.2",
  family = "game.transfer";
function unpack(rawData = raw) {
  const data = rawData;
  let p = 0;
  const docs = {};
  for (let i = 0; i < 5; i++) {
    const size = data.readUInt32LE(p + 18),
      len = data.readUInt16LE(p + 26);
    p += 30;
    const name = data.toString("ascii", p, p + len);
    p += len;
    docs[name] = JSON.parse(data.toString("ascii", p, p + size));
    p += size;
  }
  return docs;
}
test("real Go ZIP and closed vocabulary", () => {
  assert.deepEqual(Buffer.from(verify(raw, release, family)), raw);
  for (const mutate of [
    (s) => (s.gpus[0].model += " CANARY"),
    (s) => (s.gpus[0].luid = "FAKE"),
    (s) => (s.gpus[1].vendor = "intel"),
    (s) => (s.gpus[1].driver_umd = [1, 2, 3, 65535]),
    (s) => (s.gpus[1].driver_umd = "CANARY"),
    (s) => (s.gpus[0].model = "C:\\Users\\FAKE"),
    (s) => s.gpus.push(...s.gpus, ...s.gpus),
    (s) => (s.render_slot = 2),
    (s) => (s.uid = "100001"),
    (s) => (s.cpu.cores = 42),
    (s) => (s.cpu.model += "@CANARY"),
    (s) => (s.volume.path = "CANARY"),
    (s) => (s.display = {}),
    (_, d) => (d["manifest.json"].policy = 1),
    (_, d) => (d["launcher.json"].token = "CANARY"),
    (_, d) => (d["fault.json"].win32 = 5),
    (_, d) => (d["timeline.json"].at(-1).phase = "range"),
  ]) {
    const d = unpack();
    mutate(d["system.json"], d);
    assert.throws(() => verify(build(d), release, family));
  }
  for (const index of [
    0,
    4,
    6,
    8,
    10,
    14,
    18,
    22,
    26,
    28,
    30,
    raw.length - 1,
  ]) {
    const bad = Buffer.from(raw);
    bad[index] ^= 1;
    assert.throws(() => verify(bad, release, family));
  }
  assert.throws(() => verify(Buffer.concat([raw, raw]), release, family));
});
test("Workers with real local D1, R2, mocked Access JWKS and ephemeral keys", async (t) => {
  const owner = await generateKeyPair("RSA-OAEP-256", { modulusLength: 3072 }),
    access = await generateKeyPair("RS256");
  const jwk = await exportJWK(access.publicKey);
  const issuer = "https://fixture.cloudflareaccess.com";
  const common = {
    compatibilityDate: "2026-06-01",
    modules: true,
    d1Databases: { DB: "test" },
    r2Buckets: { REPORTS: "test" },
  };
  const mf = new Miniflare({
    workers: [
      {
        ...common,
        name: "ingest",
        scriptPath: "dist/worker.js",
        ratelimits: {
          LIMIT: { namespace_id: "11", simple: { limit: 100, period: 10 } },
        },
        bindings: {
          INGRESS: "input.invalid",
          RELEASE: release,
          ENABLED: "yes",
        },
      },
      {
        ...common,
        name: "admin",
        scriptPath: "dist/admin.js",
        bindings: {
          ADMIN: "admin.invalid",
          ISSUER: issuer,
          AUD: "test",
          OWNER_SUB: "owner",
        },
        outboundService: async (req) => {
          assert.equal(req.url, issuer + "/cdn-cgi/access/certs");
          return Response.json({ keys: [{ ...jwk, kid: "key" }] });
        },
      },
    ],
  });
  t.after(() => mf.dispose());
  const db = await mf.getD1Database("DB", "ingest"),
    bucket = await mf.getR2Bucket("REPORTS", "ingest");
  await db.exec(
    readFileSync("schema.sql", "utf8")
      .replaceAll("\n", " ")
      .replaceAll(";", ";\n"),
  );
  const ingress = await mf.getWorker("ingest"),
    admin = await mf.getWorker("admin");
  async function post(route, b, key = "", channel) {
    const zip = route === "reports";
    return ingress.fetch("https://input.invalid/v2/" + route, {
      method: "POST",
      headers: {
        "Content-Type": zip ? "application/zip" : "application/json",
        ...(key ? { Authorization: "Bearer " + key } : {}),
        ...(channel ? { "Noyabox-Channel": channel } : {}),
      },
      body: zip ? b : JSON.stringify(b),
    });
  }
  const issue = async (b, reportFamily = family, extra = {}) =>
    post("grants", {
      family: reportFamily,
      policy: 6,
      nonce: random(32),
      stats: 0,
      ...extra,
      release,
      schema: 3,
      sha256: await hash(b),
      size: b.length,
    });
  for (const [worker, url] of [
    [ingress, "http://input.invalid/v2/grants"],
    [admin, "http://admin.invalid/list"],
    [ingress, "https://input.invalid/v2/grants?bad=1"],
    [ingress, "https://other.invalid/v2/grants"],
  ]) {
    const res = await worker.fetch(url, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: "{}",
    });
    assert.equal(res.status, 403);
  }
  const ready = await ingress.fetch("https://input.invalid/v2/availability", {
    method: "HEAD",
  });
  assert.equal(ready.status, 204);
  assert.equal(ready.headers.get("Noyabox-Policy"), "6");
  assert.equal(ready.headers.get("Noyabox-Storage-Format"), "zip-1");
  assert.equal((await issue(raw, family, { policy: 5 })).status, 422);
  assert.equal((await issue(raw, family, { nonce: undefined })).status, 422);
  assert.equal((await issue(raw, family, { policy: 7 })).status, 422);
  const generated = await Promise.all(
    Array.from(
      { length: 8 },
      async () =>
        await (
          await issue(raw, family, { nonce: undefined, policy: 7 })
        ).json(),
    ),
  );
  assert.ok(generated.every((g) => /^[0-9a-f]{32}$/.test(g.id)));
  assert.equal(new Set(generated.map((g) => g.id)).size, generated.length);
  assert.equal(ready.headers.get("Noyabox-Retention-Days"), "30");
  assert.equal(ready.headers.get("Noyabox-Hardware"), "3");
  assert.equal(
    (await issue(raw, family, { policy: 3, stats: undefined })).status,
    400,
  );
  assert.equal((await issue(raw, family, { policy: 3, stats: 1 })).status, 422);
  for (const stats of [0, 1])
    assert.equal((await issue(raw, family, { policy: 4, stats })).status, 422);
  assert.equal((await issue(raw, family, { stats: undefined })).status, 400);
  for (const stats of [null, "0", true, -1, 1, 2])
    assert.equal((await issue(raw, family, { stats })).status, 422);
  assert.equal(ready.headers.get("Noyabox-Release"), release);
  assert.equal(ready.headers.get("Noyabox-Reference"), "1");
  assert.equal(await db.prepare("SELECT 1 FROM hardware").first(), null);
  const grant = await issue(raw);
  assert.equal(grant.status, 201);
  const { id, upload, receipt } = await grant.json();
  const acceptedAt = now();
  const result = await Promise.all([
    post("reports", raw, upload),
    post("reports", raw, upload),
  ]);
  assert.deepEqual(result.map((x) => x.status).sort(), [201, 403]);
  assert.equal((await post("delete", { id }, upload)).status, 403);
  assert.equal((await post("status", { id }, id)).status, 403);
  assert.equal(
    (await (await post("status", { id }, receipt)).json()).state,
    "ready",
  );
  const read = async (
    sub,
    target = id,
    route = "read-plain",
    body,
    service = admin,
  ) => {
    const jwt = await new SignJWT({})
      .setProtectedHeader({ alg: "RS256", kid: "key" })
      .setIssuedAt()
      .setExpirationTime("5m")
      .setSubject(sub)
      .setIssuer(issuer)
      .setAudience("test")
      .sign(access.privateKey);
    return service.fetch("https://admin.invalid/" + route, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "Cf-Access-Jwt-Assertion": jwt,
      },
      body: JSON.stringify(
        body ??
          (route === "list" ||
          route === "hardware" ||
          route === "hardware-opt-ins"
            ? {}
            : { id: target }),
      ),
    });
  };
  assert.equal((await read("other")).status, 403);
  const r = await read("owner");
  assert.equal(r.status, 200);
  assert.equal(r.headers.get("content-type"), "application/zip");
  assert.equal(r.headers.get("cache-control"), "private, no-store");
  const body = Buffer.from(await r.arrayBuffer());
  assert.deepEqual(body, raw);
  const docs = verifyStored(body);
  assert.deepEqual(Object.keys(docs), [
    "manifest.json",
    "fault.json",
    "system.json",
    "launcher.json",
    "timeline.json",
  ]);
  assert.equal(docs["fault.json"].win32, 32);
  assert(
    !body.includes("uid") &&
      !body.includes("identity.json") &&
      !body.includes("issue_id"),
  );
  assert.equal((await read("owner", id, "read")).status, 404);
  for (const invalid of [
    {},
    { id: id.toUpperCase() + "X" },
    { id, uid: "123" },
    { id, limit: 3 },
  ]) {
    assert.equal((await read("owner", id, "read-plain", invalid)).status, 400);
  }
  assert.equal(
    (
      await admin.fetch("https://admin.invalid/read-plain", {
        method: "POST",
        body: JSON.stringify({ id }),
        headers: { "Content-Type": "application/json" },
      })
    ).status,
    403,
  );
  const row = await db
    .prepare("SELECT * FROM reports WHERE id=?")
    .bind(id)
    .first();
  assert.match(row.object_key, /^v5\/[0-9a-f]{48}$/);
  assert.equal(row.digest, null);
  assert.equal(row.family, null);
  assert.equal(row.release, null);
  assert(
    row.expires >= acceptedAt + 30 * 86400 && row.expires <= now() + 30 * 86400,
  );
  assert.equal(
    (await (await post("status", { id }, receipt)).json()).expires,
    row.expires,
  );
  // Pause at the R2 boundary with real D1 and the same signed Access token.
  // The response must not leak even a partial body after a concurrent change.
  const { default: ownerWorker } = await import("./admin.js");
  const realFetch = globalThis.fetch;
  const jwks = t.mock.method(globalThis, "fetch", async (url, ...args) =>
    String(url) === issuer + "/cdn-cgi/access/certs"
      ? Response.json({ keys: [{ ...jwk, kid: "key" }] })
      : realFetch(url, ...args),
  );
  try {
    for (const race of ["deleting", "expired", "replaced"]) {
      let raced = false;
      const service = {
        fetch: (url, init) =>
          ownerWorker.fetch(new Request(url, init), {
            ADMIN: "admin.invalid",
            ISSUER: issuer,
            AUD: "test",
            OWNER_SUB: "owner",
            DB: db,
            REPORTS: {
              async get(key) {
                const obj = await bucket.get(key);
                const expires = race === "expired" ? now() : row.expires;
                await db
                  .prepare(
                    "UPDATE reports SET state=?,expires=?,purge=?,object_key=? WHERE id=?",
                  )
                  .bind(
                    race === "deleting" ? "deleting" : "ready",
                    expires,
                    expires,
                    race === "replaced" ? "v5/" + random(24) : key,
                    id,
                  )
                  .run();
                raced = true;
                return obj;
              },
            },
          }),
      };
      const denied = await read("owner", id, "read-plain", undefined, service);
      assert(raced, race);
      assert.equal(denied.status, 404);
      assert.equal(await denied.text(), "{}");
      await db
        .prepare(
          "UPDATE reports SET state='ready',expires=?,purge=?,object_key=? WHERE id=?",
        )
        .bind(row.expires, row.expires, row.object_key, id)
        .run();
    }
  } finally {
    jwks.mock.restore();
  }
  // In a rollback only the intake closes. The approved reader, status,
  // deletion and cleanup must remain available on the same bindings.
  const paused = (path, init = {}) =>
    worker.fetch(new Request("https://input.invalid/v2/" + path, init), {
      ENABLED: "no",
      INGRESS: "input.invalid",
      RELEASE: release,
      DB: db,
      REPORTS: bucket,
      LIMIT: { limit: async () => ({ success: true }) },
    });
  assert.equal((await paused("availability", { method: "HEAD" })).status, 503);
  const json = {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ id }),
  };
  assert.equal((await paused("grants", json)).status, 503);
  assert.equal((await paused("hardware", json)).status, 503);
  assert.equal(
    (
      await paused("reports", {
        method: "POST",
        headers: { "Content-Type": "application/zip" },
        body: raw,
      })
    ).status,
    503,
  );
  assert.equal((await paused("delete", json)).status, 403);
  const proof = {
    ...json,
    headers: { ...json.headers, Authorization: "Bearer " + receipt },
  };
  assert.equal((await (await paused("status", proof)).json()).state, "ready");
  const opts = { httpMetadata: { contentType: "application/zip" } };
  const badDocs = unpack();
  badDocs["manifest.json"].release = "LEAK_CANARY";
  const manual = unpack();
  manual["manifest.json"].kind = "manual";
  const uid = unpack();
  uid["launcher.json"].uid = "100001";
  for (const data of [
    build(badDocs),
    build(manual),
    build(uid),
    Buffer.alloc(16385),
    Buffer.concat([raw, Buffer.from("extra")]),
  ]) {
    await bucket.put(row.object_key, data, opts);
    assert.equal((await read("owner")).status, 404);
  }
  await bucket.put(row.object_key, raw, {
    httpMetadata: { contentType: "application/jose" },
  });
  assert.equal((await read("owner")).status, 404);
  await bucket.put(row.object_key, raw, opts);
  assert.equal((await read("owner")).status, 200);
  assert(
    await db
      .prepare("SELECT 1 FROM audit WHERE action='read-plain' AND ref=?")
      .bind(await hash(id))
      .first(),
  );
  assert.equal((await read("other", id, "list")).status, 403);
  const list = await (await read("owner", id, "list")).json();
  assert.equal(list.length, 1);
  assert.equal(list[0].expires, row.expires);
  assert.deepEqual(Object.keys(list[0]).sort(), ["expires", "id"]);
  assert.equal((await read("owner", id, "delete")).status, 404);
  for (const name of ["patch.blocked", "patch.failure", "network.pressure"]) {
    const data = cases.find((c) => c[0] === name + ".zip")[1];
    const grant = await (await issue(data, name)).json();
    assert.equal((await post("reports", data, grant.upload)).status, 201);
    const docs = verifyStored(
      new Uint8Array(await (await read("owner", grant.id)).arrayBuffer()),
    );
    assert.equal(docs["manifest.json"].schema, 3);
    assert.equal(docs["manifest.json"].family, name);
    assert.equal(
      (await post("delete", { id: grant.id }, grant.receipt)).status,
      200,
    );
    assert.equal((await read("owner", grant.id)).status, 404);
  }
  assert.equal((await bucket.list()).objects.length, 1);
  for (const b of [
    Buffer.concat([raw, Buffer.from("x")]),
    Buffer.from(raw).fill(8, 8, 9),
    Buffer.from(raw).fill(47, 30, 31),
  ]) {
    const k = await (await issue(b)).json();
    assert.equal((await post("reports", b, k.upload)).status, 422);
  }
  assert.equal((await issue(Buffer.alloc(16385))).status, 422);
  const dead = await (await issue(raw)).json();
  await db
    .prepare("UPDATE reports SET expires=? WHERE id=?")
    .bind(now() - 1, dead.id)
    .run();
  assert.equal((await post("reports", raw, dead.upload)).status, 403);
  assert.equal((await paused("delete", proof)).status, 200);
  assert.equal((await read("owner")).status, 404);
  assert.equal((await bucket.list()).objects.length, 0);
  assert.equal((await post("delete", { id }, receipt)).status, 200);
  // An ID is public. It cannot authorize a write, lookup, status, or delete.
  const nonce = "b".repeat(64);
  const ref = (await hash("NoyaBox/issue/v1/" + nonce)).slice(0, 32);
  assert.equal((await issue(raw, family, { id: ref })).status, 400);
  for (const bad of [ref, "x".repeat(64), [], null])
    assert.equal((await issue(raw, family, { nonce: bad })).status, 422);
  const first = await (await issue(raw, family, { nonce })).json();
  assert.equal(first.id, ref);
  assert.equal((await issue(raw, family, { nonce })).status, 409);
  assert.equal((await read("owner", ref)).status, 404);
  await db
    .prepare("UPDATE reports SET expires=? WHERE id=?")
    .bind(now() - 1, ref)
    .run();
  const fresh = await (await issue(raw, family, { nonce })).json();
  assert.equal(fresh.id, ref);
  assert.notEqual(fresh.upload, first.upload);
  assert.equal((await post("reports", raw, first.upload)).status, 403);
  assert.equal((await post("reports", raw, fresh.upload)).status, 201);
  assert.equal((await issue(raw, family, { nonce })).status, 409);
  assert.equal((await read("other", ref)).status, 403);
  for (const key of [ref, nonce, fresh.upload]) {
    assert.equal((await post("delete", { id: ref }, key)).status, 403);
    assert.equal((await post("status", { id: ref }, key)).status, 403);
  }
  assert.notEqual(
    (
      await db
        .prepare("SELECT object_key FROM reports WHERE id=?")
        .bind(ref)
        .first()
    ).object_key,
    ref,
  );
  assert.equal(
    verifyStored(
      new Uint8Array(await (await read("owner", ref)).arrayBuffer()),
    )["fault.json"].win32,
    32,
  );
  assert.equal((await post("delete", { id: ref }, fresh.receipt)).status, 200);
  assert.equal((await read("owner", ref)).status, 404);
  assert.equal((await post("reports", raw, fresh.upload)).status, 403);
  assert.equal(
    await db.prepare("SELECT 1 FROM reports WHERE id=?").bind(ref).first(),
    null,
  );
  const k = await (await issue(raw)).json();
  assert.equal((await post("reports", raw, k.upload)).status, 201);
  await db
    .prepare("UPDATE reports SET expires=0,purge=0 WHERE id=?")
    .bind(k.id)
    .run();
  assert.equal((await read("owner", k.id)).status, 404);
  await ingress.scheduled();
  assert.equal((await bucket.list()).objects.length, 0);
  // Six fault reports, including extended families, produced no votes.
  const samples = async () =>
    (await db.prepare("SELECT n FROM hardware_opt_in_batch").first())?.n ?? 0;
  const prior = await samples();
  assert.equal(prior, 0);
  assert.equal(await db.prepare("SELECT 1 FROM hardware").first(), null);
  // Seed both generations of historical JWE without rewriting their payload.
  const history = async (prefix, days) => {
    const old = await (await issue(raw)).json();
    const legacyKey = prefix + "d".repeat(48),
      legacyExpiry = now() + days * 86400;
    for (const domain of [
      "",
      "NoyaBox/grant/4/0/",
      "NoyaBox/grant/4/1/",
      "NoyaBox/grant/5/1/",
      "NoyaBox/grant/6/1/",
    ]) {
      await db
        .prepare("UPDATE reports SET upload=? WHERE id=?")
        .bind(await hash(domain + old.upload), old.id)
        .run();
      assert.equal((await post("reports", raw, old.upload)).status, 403);
    }
    const oldSealed = await new CompactEncrypt(raw)
      .setProtectedHeader({
        alg: "RSA-OAEP-256",
        enc: "A256GCM",
        kid: "test",
        schema: 2,
        id: old.id,
        expires: legacyExpiry,
      })
      .encrypt(owner.publicKey);
    await bucket.put(legacyKey, oldSealed);
    await db
      .prepare(
        "UPDATE reports SET state='ready',object_key=?,expires=?,purge=?,upload=NULL WHERE id=?",
      )
      .bind(legacyKey, legacyExpiry, legacyExpiry, old.id)
      .run();
    await ingress.scheduled();
    assert.equal(
      (await (await post("status", { id: old.id }, old.receipt)).json())
        .expires,
      legacyExpiry,
    );
    assert.equal((await read("owner", old.id)).status, 404);
    const response = await read("owner", old.id, "read");
    assert.equal(response.headers.get("content-type"), "application/jose");
    assert.equal(await response.text(), oldSealed);
    const docs = await openReport(
      oldSealed,
      owner.privateKey,
      old.id,
      release,
      "test",
    );
    assert.equal(docs["fault.json"].win32, 32);
    await assert.rejects(
      openReport(oldSealed, owner.privateKey, "0".repeat(32), release, "test"),
    );
    assert.equal(await samples(), prior);
    return old;
  };
  const old = await history("", 7),
    encrypted = await history("v4/", 30);
  const oldBoard = async () => (await read("owner", id, "hardware")).json();
  const board = async () =>
    (await read("owner", id, "hardware-opt-ins")).json();
  assert.equal((await read("other", id, "hardware-opt-ins")).status, 403);
  assert.equal((await read("other", id, "hardware")).status, 403);
  for (const body of [
    { id },
    { dimension: "gpu" },
    { from: 0 },
    [],
    { limit: 3 },
  ])
    for (const route of ["hardware", "hardware-opt-ins"])
      assert.notEqual((await read("owner", id, route, body)).status, 200);
  assert.equal((await post("hardware", {}, receipt)).status, 403);
  const empty = {
    version: 2,
    unit: "opt_ins",
    minimum: 10,
    step: 10,
    batch: 50,
    rows: [],
  };
  assert.deepEqual(await board(), empty);
  const legacyBoard = { ...empty, rows: [], version: 1, unit: "fault_reports" };
  assert.deepEqual(await oldBoard(), legacyBoard);
  await db.exec("INSERT INTO hardware VALUES('cpu','Intel Core i7',20,20)");
  legacyBoard.rows.push({
    dimension: "cpu",
    label: "Intel Core i7",
    count: 20,
  });
  assert.deepEqual(await oldBoard(), legacyBoard);
  const hw = {
    policy: 6,
    release,
    day: Math.floor(now() / 86400),
    nonce: random(32),
    gpu: "NVIDIA GeForce RTX 4060 Laptop GPU",
    cpu: "Intel Core i7",
    ram: 3,
    vram: 3,
  };
  for (const patch of [
    { uid: "123456" },
    { id },
    { driver: "CANARY" },
    { family: "game.transfer" },
    { gpu: "CANARY" },
    { cpu: "Intel Core i7-12700H" },
    { ram: 6 },
    { vram: 7 },
    { vram: "3" },
    { cpu: [] },
    { gpu: null },
    { policy: 5 },
    { release: "v0.1.0" },
    { day: hw.day - 2 },
    { day: hw.day + 1 },
    { nonce: id },
    { nonce: undefined },
    { cpu: "", gpu: "", ram: 0, vram: 0 },
  ]) {
    const status = (await post("hardware", { ...hw, ...patch })).status;
    assert.ok(status === 400 || status === 422, JSON.stringify(patch));
  }
  assert.equal(await db.prepare("SELECT 1 FROM hardware_dedup").first(), null);
  // Six simultaneous POSTs, a lost acknowledgement and a mutated replay.
  for (const r of await Promise.all(
    Array.from({ length: 6 }, () => post("hardware", hw)),
  )) {
    assert.equal(r.status, 200);
    assert.deepEqual(await r.json(), { state: "accepted" });
  }
  assert.equal(
    (await post("hardware", { ...hw, gpu: "", ram: 1 })).status,
    200,
  );
  assert.equal(await samples(), 1);
  const proofs = (await db.prepare("SELECT * FROM hardware_dedup").all())
    .results;
  assert.deepEqual(proofs, [
    {
      proof: await hash("NoyaBox/opt-in/3/" + hw.nonce),
      expires: (hw.day + 2) * 86400,
      claim: null,
    },
  ]);
  assert.deepEqual(await board(), empty);
  // A report must never affect either population.

  const once = await (await issue(raw)).json();
  const concurrent = await Promise.all(
    Array.from({ length: 6 }, () => post("reports", raw, once.upload)),
  );
  assert.deepEqual(
    concurrent.map((r) => r.status).sort(),
    [201, 403, 403, 403, 403, 403],
  );
  const tally = async () =>
    (
      await db
        .prepare("SELECT * FROM hardware_opt_ins ORDER BY dimension")
        .all()
    ).results;
  const one = await tally();
  assert.equal(one.length, 4);
  for (const item of one) {
    assert.deepEqual(Object.keys(item).sort(), [
      "dimension",
      "label",
      "samples",
      "shown",
    ]);
    assert.equal(item.samples, prior + 1);
    assert.equal(item.shown, 0);
  }
  assert.deepEqual(await board(), empty);
  assert.equal(
    (await post("delete", { id: once.id }, once.receipt)).status,
    200,
  );
  assert.equal(
    await db.prepare("SELECT 1 FROM reports WHERE id=?").bind(once.id).first(),
    null,
  );
  assert.equal(
    (await post("delete", { id: once.id }, once.receipt)).status,
    200,
  );
  assert.equal((await post("delete", { id: once.id }, once.id)).status, 403);
  assert.deepEqual(await tally(), one);
  const malformed = Buffer.from(raw);
  malformed[8] = 8;
  const bad = await (await issue(malformed)).json();
  assert.equal((await post("reports", malformed, bad.upload)).status, 422);
  assert.deepEqual(await tally(), one);
  // The whole sample rolls back on a failed increment.
  await assert.rejects(
    contribute(db, "rollback", now() + 10, [
      ...sampleValues(hw),
      ["bad", "bad"],
    ]),
  );
  assert.equal(
    await db
      .prepare("SELECT 1 FROM hardware_dedup WHERE proof='rollback'")
      .first(),
    null,
  );
  assert.deepEqual(await tally(), one);
  const vote = async (extra = {}) =>
    assert.equal(
      (await post("hardware", { ...hw, nonce: random(32), ...extra })).status,
      200,
    );
  await vote({ gpu: "NVIDIA GeForce RTX 4090" });
  for (let i = 2; i < 49; i += 5)
    await Promise.all(
      Array.from({ length: Math.min(5, 49 - i) }, () => vote()),
    );
  assert.deepEqual(await board(), empty);
  await vote();
  const deliver = async (data) => {
    const k = await (await issue(data)).json();
    assert.equal((await post("reports", data, k.upload)).status, 201);
    return k;
  };
  const last = await deliver(raw);
  const sample = await deliver(raw);
  const expected = {
    ...empty,
    rows: [
      {
        dimension: "gpu",
        label: "NVIDIA GeForce RTX 4060 Laptop GPU",
        count: 40,
      },
      { dimension: "cpu", label: "Intel Core i7", count: 50 },
      { dimension: "ram", label: "16-32 GiB", count: 50 },
      { dimension: "vram", label: "4-8 GiB", count: 50 },
    ],
  };
  assert.deepEqual(await board(), expected);
  // Simulate the clock at the cutoff by shifting only the stored deadlines.
  // Both new and legacy must fail closed even when the scheduled job is late.
  for (const entry of [sample, old, encrypted]) {
    const { id, receipt } = entry;
    const path = entry === sample ? "read-plain" : "read";
    const obj = await db
      .prepare("SELECT object_key FROM reports WHERE id=?")
      .bind(id)
      .first();
    assert(await bucket.head(obj.object_key));
    const set = async (until, purge = until) =>
      db
        .prepare("UPDATE reports SET expires=?,purge=? WHERE id=?")
        .bind(until, purge, id)
        .run();
    await set(now() + (entry === old ? 8 : 31) * 86400);
    assert.equal((await read("owner", id, path)).status, 404);
    await set(now() + 10);
    assert.equal((await read("owner", id, path)).status, 200);
    await set(now());
    assert.equal((await read("owner", id, path)).status, 404);
    assert.equal(
      (await (await post("status", { id }, receipt)).json()).state,
      "expired",
    );
    assert(
      !(await (await read("owner", id, "list")).json()).some(
        (x) => x.id === id,
      ),
    );
    await ingress.scheduled();
    assert.equal(await bucket.head(obj.object_key), null);
    assert.equal(
      await db.prepare("SELECT 1 FROM reports WHERE id=?").bind(id).first(),
      null,
    );
  }
  assert.equal(
    (await post("delete", { id: last.id }, last.receipt)).status,
    200,
  );
  await db.prepare("UPDATE reports SET expires=0,purge=0").run();
  for (let i = 0; i < 6; i++) await ingress.scheduled();
  assert.equal((await bucket.list()).objects.length, 0);
  assert.deepEqual(await board(), expected);
  assert.equal(await db.prepare("SELECT 1 FROM reports").first(), null);
  assert.equal(
    await db.prepare("SELECT 1 FROM audit WHERE ref<>'-'").first(),
    null,
  );
  await db.prepare("UPDATE confirmations SET expires=0").run();
  await ingress.scheduled();
  assert.equal(
    (await post("status", { id: once.id }, once.receipt)).status,
    403,
  );

  assert.deepEqual(await oldBoard(), legacyBoard);
  await db.prepare("UPDATE hardware_dedup SET expires=0").run();
  await ingress.scheduled();
  assert.equal(await db.prepare("SELECT 1 FROM hardware_dedup").first(), null);
  assert.deepEqual(await board(), expected);
  // Use the real Go queue and HTTP client against the isolated Worker.
  // Match the manual ZIP ID to the owner-only validated archive.
  const dir = mkdtempSync(join(tmpdir(), "reference-"));
  const routes = [];
  let delivered = "";
  const bridge = createServer(async (req, res) => {
    try {
      const route = req.url;
      routes.push(route);
      if (route === "/v2/availability") {
        const r = await ingress.fetch("https://input.invalid" + route, {
          method: "HEAD",
        });
        res.writeHead(r.status, Object.fromEntries(r.headers));
        res.end();
        return;
      }
      const parts = [];
      for await (const piece of req) parts.push(piece);
      const body = Buffer.concat(parts);
      const response = await post(
        route.slice(4),
        route === "/v2/reports" ? body : JSON.parse(body),
        req.headers.authorization?.slice(7),
        req.headers["noyabox-channel"],
      );
      const ack = await response.json();
      if (route === "/v2/reports") {
        assert.equal(response.status, 201);
        const ownerResponse = await read("owner", ack.id);
        assert.equal(ownerResponse.status, 200);
        const result = verifyStored(
          new Uint8Array(await ownerResponse.arrayBuffer()),
        );
        assert.equal(result["fault.json"].win32, 32);
        delivered = ack.id;
      }
      res.writeHead(response.status, { "Content-Type": "application/json" });
      res.end(JSON.stringify(ack));
    } catch {
      res.writeHead(500);
      res.end();
    }
  });
  await new Promise((ok, reject) =>
    bridge.once("error", reject).listen(0, "127.0.0.1", ok),
  );
  try {
    await promisify(execFile)(
      "go",
      [
        "test",
        "-count=1",
        "-run",
        "^TestReferenceWorkerBridge$",
        "./internal/diagnostics",
      ],
      {
        cwd: "..",
        env: {
          ...process.env,
          NOYABOX_TEST_WORKER_PORT: String(bridge.address().port),
          NOYABOX_TEST_REFERENCE_DIR: dir,
        },
      },
    );
    assert.match(delivered, /^[a-f0-9]{32}$/);
    assert.equal(readFileSync(join(dir, "public-id"), "ascii"), delivered);
    assert.deepEqual(routes, [
      "/v2/availability",
      "/v2/hardware",
      "/v2/grants",
      "/v2/reports",
      "/v2/delete",
    ]);
    assert.equal((await read("owner", delivered)).status, 404);
    assert.equal((await bucket.list()).objects.length, 0);
  } finally {
    bridge.close();
    rmSync(dir, { recursive: true });
  }
  assert.equal(await samples(), 1);
  await db
    .prepare(
      "UPDATE budget SET used=CASE WHEN slot LIKE '%optin' THEN 2000 ELSE ? END",
    )
    .bind(channels.automatic.grants)
    .run();
  assert.equal((await post("hardware", hw)).status, 429);
  assert.equal((await issue(raw)).status, 429);
});
test("every enabled Go operation, with and without hardware", () => {
  assert.equal(cases.length, 41);
  for (const [name, bytes] of cases) {
    const family = JSON.parse(
      bytes.toString("ascii", 43, 43 + bytes.readUInt32LE(18)),
    ).family;
    assert.doesNotThrow(() => verify(bytes, release, family), name);
  }
});
test("Reject identity, arbitrary data and non-actionable v3 reports", () => {
  for (const [name, modify] of [
    ["patch.blocked", (p) => (p.lookup = "next_missing_canary")],
    ["patch.blocked", (p) => (p.parts_http = "2xx")],
    ["patch.blocked", (p) => (p.local.game = "C:\\Users\\FAKE")],
    ["patch.blocked", (p) => (p.local.resource = "100001")],
    ["patch.blocked", (p) => (p.source = "cache")],
    ["patch.blocked", (p) => (p.probe = "maintenance")],
    ["patch.blocked", (p) => (p.selected = 16)],
    ["patch.failure", (p) => (p.uid = "100001")],
    ["patch.failure", (p) => (p.modules[0][1] = -1)],
    ["patch.failure", (p) => (p.reason = "unchanged")],
    ["network.pressure", (p) => (p.bytes = 1)],
    ["network.pressure", (p) => (p.category = "download")],
    ["network.pressure", (p) => (p.url = "CANARY")],
    ["network.pressure", (p) => p.failures.push(1)],
  ]) {
    const docs = unpack(cases.find((c) => c[0] === name + ".zip")[1]);
    const f = docs["fault.json"];
    modify(f.patch ?? f.network[0]);
    assert.throws(() => verify(build(docs), release, name));
  }
});

test("band labels are closed and empty dimensions never count", () => {
  assert.deepEqual(sampleValues({ cpu: "", gpu: "", ram: 5, vram: 6 }), [
    ["ram", ">64 GiB"],
    ["vram", ">16 GiB"],
  ]);
  assert.deepEqual(
    sampleValues({
      cpu: "Intel Core i7",
      gpu: "Intel Iris Xe Graphics",
      ram: 0,
      vram: 0,
    }),
    [
      ["gpu", "Intel Iris Xe Graphics"],
      ["cpu", "Intel Core i7"],
    ],
  );
});
test("R2 expiry rules cover the three disjoint key formats and additive D1 upgrade", () => {
  const { rules } = JSON.parse(readFileSync("r2-lifecycle.json", "utf8"));
  for (const prefix of ["v5/", "v4/", ..."0123456789abcdef"]) {
    const key = prefix + "0".repeat(48);
    const matches = rules.filter(
      (r) => r.enabled && key.startsWith(r.conditions.prefix),
    );
    assert.equal(matches.length, 1);
    assert.deepEqual(matches[0].deleteObjectsTransition.condition, {
      type: "Age",
      maxAge: 86400 * (prefix.endsWith("/") ? 30 : 7),
    });
  }
  const migration = readFileSync("upgrade-v4.sql", "utf8");
  const optIns = readFileSync("upgrade-opt-ins.sql", "utf8");
  assert(readFileSync("schema.sql", "utf8").endsWith(migration + optIns));
  assert.doesNotMatch(optIns, /UPDATE|DELETE|DROP|ALTER/i);
  assert.doesNotMatch(migration, /UPDATE|DELETE|DROP|ALTER/i);
});

test("pre-v4 -> v4 -> v5 preserves reports, expiry and hardware totals", async (t) => {
  const mf = new Miniflare({
    modules: true,
    script: "export default {}",
    d1Databases: ["DB"],
  });
  t.after(() => mf.dispose());
  const db = await mf.getD1Database("DB");
  const apply = (s) => db.exec(s.replaceAll("\n", " ").replaceAll(";", ";\n"));
  const schema = readFileSync("schema.sql", "utf8"),
    v4 = readFileSync("upgrade-v4.sql", "utf8"),
    optIns = readFileSync("upgrade-opt-ins.sql", "utf8"),
    index = readFileSync("upgrade-purge-index.sql", "utf8");
  const insert = (id, prefix, days) =>
    db
      .prepare(
        "INSERT INTO reports(id,state,receipt,expires,purge,object_key) VALUES(?, 'ready','fixture',?,?,?)",
      )
      .bind(id, days * 86400, days * 86400, prefix + id.repeat(48))
      .run();
  const rows = async () =>
    (await db.prepare("SELECT * FROM reports ORDER BY id").all()).results;
  await apply(schema.replace(v4, "").replace(index, "").replace(optIns, ""));
  await insert("a", "", 7);
  const legacy = await rows();
  await apply(v4);
  assert.deepEqual(await rows(), legacy);
  await insert("b", "v4/", 30);
  await db.exec(
    "INSERT INTO hardware(dimension,label,samples) VALUES('ram','unknown',1)",
  );
  const prev = await rows();
  await apply(index);
  await apply(index);
  assert.deepEqual(await rows(), prev);
  const available = () =>
    worker.fetch(
      new Request("https://input.invalid/v2/availability", { method: "HEAD" }),
      {
        ENABLED: "yes",
        INGRESS: "input.invalid",
        RELEASE: release,
        DB: db,
        REPORTS: {},
        LIMIT: { limit: async () => ({ success: true }) },
      },
    );
  assert.notEqual((await available()).status, 204);
  await apply(optIns);
  await apply(optIns);
  assert.equal((await available()).status, 204);
  assert.equal(
    await db.prepare("SELECT 1 FROM hardware_opt_ins").first(),
    null,
  );

  await insert("c", "v5/", 30);
  assert.deepEqual((await rows()).slice(0, 2), prev);
  assert.equal(
    (await db.prepare("SELECT samples FROM hardware").first()).samples,
    1,
  );
});

test("cleanup index upgrades populated D1 without changing the purge batch", async (t) => {
  const mf = new Miniflare({
    modules: true,
    script: "export default {}",
    d1Databases: ["DB"],
  });
  t.after(() => mf.dispose());
  const db = await mf.getD1Database("DB");
  const migration = readFileSync("upgrade-purge-index.sql", "utf8");
  const schema = readFileSync("schema.sql", "utf8");
  assert(schema.includes(migration));
  await db.exec(
    schema.replace(migration, "").replaceAll("\n", " ").replaceAll(";", ";\n"),
  );
  await db.exec(
    "WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<7500) INSERT INTO reports(id,receipt,state,expires,purge,object_key) SELECT i,'test','ready',4102444800,4102444800,i FROM n",
  );

  // Capture the scheduled handler's actual statement on an idle pass.
  let claim;
  await worker.scheduled(null, {
    DB: {
      batch: (queries) => db.batch(queries),
      prepare(sql) {
        if (sql.startsWith("UPDATE reports")) claim = sql;
        return db.prepare(sql);
      },
    },
  });
  const run = (sql) => db.prepare(sql).bind(900, 900, 900).all();
  // All four active states, the separate expires branch, and an unexpired ticket.
  async function batches() {
    await db.exec(
      `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<${cleanupLimit + 2}) INSERT INTO reports(id,receipt,state,expires,purge,object_key) SELECT 'job'||i,'test',CASE i%4 WHEN 0 THEN 'checking' WHEN 1 THEN 'ready' WHEN 2 THEN 'storing' ELSE 'deleting' END,999,i,'job'||i FROM n`,
    );
    await db.exec(
      "INSERT INTO reports(id,receipt,state,expires,purge,object_key) VALUES('expiry','test','ready',900,902,'expiry'),('ticket','test','issued',901,901,'ticket')",
    );
    const result = [];
    for (let i = 0; i < 2; i++) {
      const rows = (await run(claim)).results;
      result.push(rows.map((r) => r.id).sort());
      await db.exec("DELETE FROM reports WHERE state='deleting' AND purge=900");
    }
    assert.equal(
      await db
        .prepare("SELECT count(*) AS n FROM reports WHERE state='ready'")
        .first("n"),
      7500,
    );
    assert.equal(
      (
        await db
          .prepare("DELETE FROM reports WHERE id='ticket' AND state='issued'")
          .run()
      ).meta.changes,
      1,
    );
    return result;
  }

  const before = await run(claim);
  assert.equal(before.results.length, 0);
  const original = await batches();
  assert.deepEqual(original, [
    Array.from({ length: cleanupLimit }, (_, i) => "job" + (i + 1)).sort(),
    ["expiry", "job" + (cleanupLimit + 1), "job" + (cleanupLimit + 2)].sort(),
  ]);
  await db.exec(migration);
  await db.exec(migration);
  const plan = await run("EXPLAIN QUERY PLAN " + claim);
  assert(
    plan.results.some((row) => row.detail.includes("reports_state_purge")),
  );
  const after = await run(claim);
  assert.deepEqual(after.results, before.results);
  assert.deepEqual(await batches(), original);
  assert(after.meta.rows_read < before.meta.rows_read / 10);
  t.diagnostic(
    `idle reads: ${before.meta.rows_read} -> ${after.meta.rows_read}`,
  );
});
test("schema 4 validates a large bounded Go trace, refuses credentials, traversal and fabricated prose", () => {
  const files = verifyStored(detail);
  assert.equal(files["manifest.json"].schema, 4);
  assert.deepEqual(Buffer.from(verify(detail, release, family, 4)), detail);
  assert.throws(() => verify(detail, release, family, 3));
  for (const change of [
    (d) => (d["summary.txt"] += "hidden"),
    (d) => (d["fault.json"].error.causes[0].parent = 1),
    (d) => (d["fault.json"].error.causes[0].message = "Bearer unsafe"),
    (d) => (d["fault.json"].error.causes[0].file = { path: "../unsafe" }),
    (d) => (d["fault.json"].error.causes[0].file = { path: "Users/Bob/file" }),
    (d) =>
      (d["fault.json"].error.causes[0].file = {
        algorithm: "sha256",
        actual: "1234",
      }),
    (d) => (d["fault.json"].error.causes[0].stack = ["C:/user/main.go:22"]),
    (d) => (d["timeline.json"][0].detail = "Cookie: test"),
    (d) => (d["timeline.json"][1].metrics = { arbitrary: 1 }),
    (d) => (d["timeline.json"][0].duration_ms = 90000),
    (d) => (d["launcher.json"].credential = "key"),
  ]) {
    const docs = structuredClone(files);
    change(docs);
    assert.throws(() => verifyStored(build(docs)));
  }
  for (const offset of [8, 18, 22, 30, detail.length - 1]) {
    const bytes = Buffer.from(detail);
    bytes[offset] ^= 1;
    assert.throws(() => verifyStored(bytes));
  }
});

test("recovered Go panic requires a consistent fatal outcome without private trace data", () => {
  const files = verifyStored(crash);
  assert.deepEqual(
    Buffer.from(verify(crash, release, "operation.failure", 4)),
    crash,
  );
  assert.equal(files["launcher.json"].op, "sync");
  assert.equal(files["fault.json"].error.causes.at(-1).errno, 5);
  assert.ok(!crash.includes(Buffer.from("PRIVATE")));
  for (const change of [
    (d) => (d["fault.json"].stage = "operation"),
    (d) => (d["fault.json"].code = "unknown"),
    (d) => (d["timeline.json"].at(-1).result = "failed"),
    (d) => (d["timeline.json"].at(-1).level = "ERROR"),
    (d) => (d["timeline.json"][1].detail = "account data"),
    (d) => (d["timeline.json"][1].file = { path: "private.json" }),
    (d) => (d["fault.json"].error.causes[0].message = "raw panic"),
    (d) => (d["fault.json"].error.causes[0].file = { path: "private.json" }),
  ]) {
    const docs = structuredClone(files);
    change(docs);
    assert.throws(() => verifyStored(build(docs)));
  }
});

test("daily log uses a separate closed vocabulary and cannot smuggle local details", () => {
  const docs = verifyStored(daily);
  assert.deepEqual(
    Buffer.from(verify(daily, release, "application.log", 4)),
    daily,
  );
  assert.throws(() => verify(daily, release, "operation.failure", 4));
  for (const change of [
    (x) => (x.detail = "Cookie: test"),
    (x) => (x.file = "assets/file"),
    (x) => (x.session = "bad"),
    (x) => (x.module = "tracker"),
    (x) => (x.action = "sync"),
    (x) => (x.at_ms += 86400000),
    (x) => (x.trace = "username"),
    (x) => (x.result = "not a result"),
  ]) {
    const other = structuredClone(docs);
    change(other["application.log"][0]);
    assert.throws(() => verifyStored(build(other)));
  }
});

// Measure the actual D1 statements, including indexes and scheduled cleanup.
// Miniflare metadata is a regression signal, not a production invoice.
async function quotaFixture(t) {
  const mf = new Miniflare({
    modules: true,
    script: "export default {}",
    d1Databases: ["DB"],
    r2Buckets: ["REPORTS"],
  });
  t.after(() => mf.dispose());
  const db = await mf.getD1Database("DB"),
    bucket = await mf.getR2Bucket("REPORTS");
  await db.exec(
    readFileSync("schema.sql", "utf8")
      .replaceAll("\n", " ")
      .replaceAll(";", ";\n"),
  );
  const usage = { read: 0, written: 0 },
    keys = [];
  function count(result) {
    usage.read += result.meta.rows_read;
    usage.written += result.meta.rows_written;
    return result;
  }
  function wrap(q) {
    return {
      q,
      bind: (...args) => wrap(q.bind(...args)),
      first: async () => count(await q.all()).results[0] ?? null,
      all: async () => count(await q.all()),
      run: async () => count(await q.run()),
    };
  }
  const env = {
    INGRESS: "input.invalid",
    RELEASE: release,
    ENABLED: "yes",
    REPORTS: bucket,
    LIMIT: {
      limit: async ({ key }) => {
        keys.push(key);
        return { success: true };
      },
    },
    DB: {
      prepare: (sql) => wrap(db.prepare(sql)),
      batch: async (rows) => (await db.batch(rows.map((r) => r.q))).map(count),
    },
  };
  function post(route, channel, data, bearer) {
    const zip = route === "reports";
    return worker.fetch(
      new Request("https://input.invalid/v2/" + route, {
        method: "POST",
        headers: {
          "Content-Type": zip ? "application/zip" : "application/json",
          ...(channel === undefined ? {} : { "Noyabox-Channel": channel }),
          ...(bearer ? { Authorization: "Bearer " + bearer } : {}),
        },
        body: zip ? data : JSON.stringify(data),
      }),
      env,
    );
  }
  const zipFor = (channel) => (channel === "daily" ? daily : detail);
  const issue = async (channel, bytes = zipFor(channel), extra = {}) =>
    post("grants", channel, {
      family: bytes === daily ? "application.log" : family,
      policy: 7,
      stats: 0,
      release,
      schema: 4,
      size: bytes.length,
      sha256: await hash(bytes),
      ...extra,
    });
  async function grant(...args) {
    const r = await issue(...args);
    assert.equal(r.status, 201);
    return r.json();
  }
  const upload = (ch, g, bytes = zipFor(ch)) =>
    post("reports", ch, bytes, g.upload);
  return { db, bucket, usage, env, keys, post, issue, grant, upload, zipFor };
}
test("paid plan allowance covers expiry, unused tickets and full pools", async (t) => {
  const { db, env, usage, grant, upload } = await quotaFixture(t);
  const meter = () => {
    const r = { ...usage };
    usage.read = usage.written = 0;
    return r;
  };
  const first = await grant("manual");
  const issued = meter();
  assert.equal((await upload("manual", first)).status, 201);
  const accepted = meter();
  await db.exec("UPDATE reports SET expires=0,purge=0");
  await worker.scheduled(null, env);
  const expired = meter();
  await grant("manual");
  await db.exec("UPDATE reports SET expires=0,purge=0");
  await worker.scheduled(null, env);
  const unused = meter();
  assert.equal(await db.prepare("SELECT 1 FROM reports").first(), null);
  const sum = (k) => Object.values(channels).reduce((n, p) => n + p[k], 0);
  const maxReports = sum("reports"),
    maxGrants = sum("grants");
  const written =
    32 *
    ((issued.written + accepted.written + expired.written) * maxReports +
      unused.written * (maxGrants - maxReports));
  t.diagnostic(
    JSON.stringify({
      issued,
      accepted,
      expired,
      unused,
      written,
      maxReports,
      maxGrants,
      sizes: [detail.length, crash.length, daily.length],
    }),
  );
  assert.ok(issued.written > 0 && expired.written > 0);
  assert.ok(written < 45_000_000);
  assert.ok(maxReports * 32 <= 850_000);
  assert.ok(sum("bytes") * 32 <= 8_600_000_000);
  assert.ok((maxGrants + maxReports + 2000) * 32 < 2_100_000);
  assert.ok(cleanupLimit * 288 > maxGrants);
});

test("capabilities bind to one pool and preserve legacy non-manual grants", async (t) => {
  const { db, keys, post, grant, issue, upload, env } = await quotaFixture(t);
  for (const [channel, data] of [
    ["manual", daily],
    ["automatic", daily],
    ["daily", detail],
    ["other", daily],
    ["constructor", detail],
  ]) {
    assert.equal((await issue(channel, data)).status, 422);
  }
  assert.equal((await issue("manual", raw, { schema: 3 })).status, 422);
  assert.equal(
    (await issue("manual", raw, { schema: 3, policy: 6, nonce: random(32) }))
      .status,
    422,
  );
  assert.equal(await db.prepare("SELECT 1 FROM budget").first(), null);
  for (const ch of ["manual", "automatic", "daily", undefined]) {
    const g = await grant(ch);
    assert.equal(keys.at(-1), "grants:" + (ch ?? "legacy"));
    for (const other of ["manual", "automatic", "daily", undefined]) {
      if (ch !== other) assert.equal((await upload(other, g)).status, 403);
    }
    assert.equal((await upload(ch, g)).status, 201);
    assert.equal(keys.at(-1), "reports:" + (ch ?? "legacy"));
    assert.equal((await upload(ch, g)).status, 403);
    assert.equal(
      (await post("status", ch, { id: g.id }, g.receipt)).status,
      ch === undefined ? 200 : 422,
    );
  }
  const legacy = await grant(undefined, daily);
  assert.equal((await upload(undefined, legacy, daily)).status, 201);
  for (const [ch, count] of [
    ["daily", 2],
    ["automatic", 2],
    ["manual", 1],
  ]) {
    const { results } = await db
      .prepare("SELECT slot,used FROM budget WHERE slot LIKE ?")
      .bind("%" + ch + ".%")
      .all();
    const used = Object.fromEntries(
      results.map((r) => [r.slot.split(".").at(-1), r.used]),
    );
    assert.deepEqual(used, {
      grants: count,
      reports: count,
      bytes: count * (ch === "daily" ? daily : detail).length,
    });
  }
  env.LIMIT.limit = async ({ key }) => ({
    success: key !== "grants:daily" && key !== "reports:automatic",
  });
  assert.equal((await issue("daily")).status, 429);
  const auto = await grant("automatic");
  assert.equal((await upload("automatic", auto)).status, 429);
  assert.equal((await upload("manual", await grant("manual"))).status, 201);
});

test("each UTC pool independently bounds concurrent tickets, attempts and actual ZIP bytes", async (t) => {
  const { db, bucket, grant, issue, upload, zipFor, post } =
    await quotaFixture(t);
  const today = Math.floor(now() / 86400);
  async function seed(ch, key, amount, date = today) {
    await db
      .prepare("INSERT OR REPLACE INTO budget VALUES (?,?)")
      .bind(date + ch + "." + key, amount)
      .run();
  }
  async function used(ch, key) {
    return db
      .prepare("SELECT used FROM budget WHERE slot=?")
      .bind(today + ch + "." + key)
      .first("used");
  }
  async function race(promises) {
    const res = await Promise.all(promises);
    assert.deepEqual(res.map((r) => r.status).sort(), [201, 429]);
    assert.deepEqual(await res.find((r) => r.status === 429).json(), {
      state: "limited",
    });
    return res.find((r) => r.ok).json();
  }
  let delivered = 0;
  for (const ch of ["daily", "automatic", "manual"]) {
    const limits = channels[ch];
    for (const key of ["grants", "reports", "bytes"]) {
      await db.exec("DELETE FROM budget");
      await seed(ch, key, limits[key], today - 1);
      const a = await grant(ch),
        b = await grant(ch);
      if (key === "grants") {
        await seed(ch, key, limits.grants - 1);
        const last = await race([issue(ch), issue(ch)]);
        assert.equal((await upload(ch, last)).status, 201);
      } else {
        await seed(
          ch,
          key,
          limits[key] - (key === "reports" ? 1 : zipFor(ch).length),
        );
        await race([upload(ch, a), upload(ch, b)]);
      }
      delivered++;
      assert.equal(await used(ch, key), limits[key]);
      const grants = await used(ch, "grants");
      assert.equal((await issue(ch)).status, 429);
      assert.equal(await used(ch, "grants"), grants);
      assert.equal(
        (await issue(undefined, zipFor(ch))).status,
        ch === "manual" ? 201 : 429,
      );
      for (const other of Object.keys(channels)) {
        if (other === ch) continue;
        const g = await grant(other);
        assert.equal((await upload(other, g)).status, 201);
        assert.equal(
          (await post("status", undefined, { id: g.id }, g.receipt)).status,
          200,
        );
        delivered++;
      }
      assert.equal((await bucket.list()).objects.length, delivered);
    }
  }
  // No borrowing even when both background pools are full.
  await db.exec("DELETE FROM budget");
  for (const ch of ["daily", "automatic"])
    for (const k of ["grants", "reports", "bytes"])
      await seed(ch, k, channels[ch][k]);
  const manual = await grant("manual");
  assert.equal((await upload("manual", manual)).status, 201);
  assert.equal(
    (await post("delete", undefined, { id: manual.id }, manual.receipt)).status,
    200,
  );
  assert.equal(await used("manual", "bytes"), detail.length);
  assert.equal((await bucket.list()).objects.length, delivered);
});

test("channel overrides can only reduce budgets, expiry stall blocks intake but not removal", async (t) => {
  const { db, grant, env, issue, upload, post } = await quotaFixture(t);
  const day = Math.floor(now() / 86400);
  const beforePause = await grant("automatic");
  env.DAILY_PERCENT = "0";
  env.AUTOMATIC_PERCENT = "0";
  for (const response of [
    await issue("daily"),
    await issue("automatic"),
    await upload("automatic", beforePause),
  ]) {
    assert.equal(response.status, 429);
    assert.deepEqual(await response.json(), { state: "limited" });
  }
  env.AUTOMATIC_PERCENT = "101";
  assert.equal((await issue("automatic")).status, 503);
  env.MANUAL_PERCENT = "1";
  await db
    .prepare("INSERT INTO budget VALUES(?,?)")
    .bind(day + "manual.grants", channels.manual.grants / 100 - 1)
    .run();
  const ok = await grant("manual");
  assert.equal((await issue("manual")).status, 429);
  assert.equal((await upload("manual", ok)).status, 201);
  env.MANUAL_PERCENT = "100";
  await db.exec("UPDATE reports SET expires=1,purge=1 WHERE state='ready'");
  assert.equal((await issue("manual")).status, 503);
  assert.equal(
    (await post("delete", undefined, { id: ok.id }, ok.receipt)).status,
    200,
  );
  assert.equal((await issue("manual")).status, 201);
});

test("only verified ZIP bytes consume storage, and a smaller report can still fit", async (t) => {
  const { db, grant, issue, upload, env } = await quotaFixture(t);
  const day = Math.floor(now() / 86400);
  const bad = await grant("manual");
  assert.equal((await upload("manual", bad, daily)).status, 422);
  assert.equal(
    await db
      .prepare("SELECT used FROM budget WHERE slot LIKE '%.bytes'")
      .first(),
    null,
  );
  assert.equal(
    await db
      .prepare("SELECT used FROM budget WHERE slot LIKE '%.reports'")
      .first("used"),
    1,
  );
  await db
    .prepare("INSERT INTO budget VALUES(?,?)")
    .bind(day + "manual.bytes", channels.manual.bytes - crash.length)
    .run();
  assert.equal((await issue("manual")).status, 429);
  const small = await grant("manual", crash, { family: "operation.failure" });
  assert.equal((await upload("manual", small, crash)).status, 201);
  assert.equal(
    await db
      .prepare("SELECT used FROM budget WHERE slot LIKE '%.bytes'")
      .first("used"),
    channels.manual.bytes,
  );
  // A failed R2 removal cannot keep unrelated expired records in this batch.
  await db.exec("UPDATE reports SET expires=1,purge=1");
  const { object_key: key } = await db
    .prepare("SELECT object_key FROM reports WHERE state='ready'")
    .first();
  await assert.rejects(
    worker.scheduled(null, {
      ...env,
      REPORTS: {
        delete: async (k) => {
          if (k === key) throw Error("temporary failure");
          await env.REPORTS.delete(k);
        },
        head: (k) => env.REPORTS.head(k),
      },
    }),
    /cleanup incomplete/,
  );
  assert.equal(
    await db.prepare("SELECT count(*) AS n FROM reports").first("n"),
    1,
  );
  assert.ok(await env.REPORTS.head(key));
  await worker.scheduled(null, env);
  assert.equal(await db.prepare("SELECT 1 FROM reports").first(), null);
  assert.equal(await env.REPORTS.head(key), null);
});
