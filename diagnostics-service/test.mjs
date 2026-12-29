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
import {
  generateKeyPair,
  exportSPKI,
  exportJWK,
  SignJWT,
  compactDecrypt,
} from "jose";
import { hash, now } from "./shared.js";
import { verify, build } from "./zip.js";

const temp = mkdtempSync(join(tmpdir(), "noyabox-"));
const target = join(temp, "fixture.zip");
execFileSync(
  "go",
  [
    "test",
    "-count=1",
    "-run",
    "^TestSynthetic(ZIP|Contract|Extended)$",
    "./internal/diagnostics",
  ],
  {
    cwd: "..",
    env: {
      ...process.env,
      NOYABOX_CONTRACT_DIR: temp,
      NOYABOX_TEST_ZIP: target,
    },
  },
);
const raw = readFileSync(target);
const cases = readdirSync(temp)
  .filter((name) => name !== "fixture.zip")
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
    (_, d) => (d["timeline.json"][1].phase = "range"),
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
          KID: "test",
          OWNER_SPKI: await exportSPKI(owner.publicKey),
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
  async function post(route, b, key = "") {
    const zip = route === "reports";
    return ingress.fetch("https://input.invalid/v2/" + route, {
      method: "POST",
      headers: {
        "Content-Type": zip ? "application/zip" : "application/json",
        ...(key ? { Authorization: "Bearer " + key } : {}),
      },
      body: zip ? b : JSON.stringify(b),
    });
  }
  const issue = async (b, reportFamily = family, extra = {}) =>
    post("grants", {
      family: reportFamily,
      ...extra,
      policy: 3,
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
  assert.equal(ready.headers.get("Noyabox-Policy"), "3");
  assert.equal(ready.headers.get("Noyabox-Release"), release);
  assert.equal(ready.headers.get("Noyabox-Reference"), "1");
  const grant = await issue(raw);
  assert.equal(grant.status, 201);
  const { id, upload, receipt } = await grant.json();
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
  const read = async (sub, target = id, route = "read") => {
    const jwt = await new SignJWT({})
      .setProtectedHeader({ alg: "RS256", kid: "key" })
      .setIssuedAt()
      .setExpirationTime("5m")
      .setSubject(sub)
      .setIssuer(issuer)
      .setAudience("test")
      .sign(access.privateKey);
    return admin.fetch("https://admin.invalid/" + route, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "Cf-Access-Jwt-Assertion": jwt,
      },
      body: JSON.stringify(route === "list" ? {} : { id: target }),
    });
  };
  assert.equal((await read("other")).status, 403);
  const r = await read("owner");
  assert.equal(r.status, 200);
  const text = await r.text();
  assert.equal(
    (await openReport(text, owner.privateKey, id, release, "test"))[
      "fault.json"
    ].win32,
    32,
  );
  await assert.rejects(
    openReport(text, owner.privateKey, "0".repeat(32), release, "test"),
  );
  assert(!text.includes("Intel"));
  const { plaintext, protectedHeader } = await compactDecrypt(
    text,
    owner.privateKey,
  );
  assert.equal(protectedHeader.id, id);
  assert.equal(protectedHeader.schema, 2);
  assert.equal((await read("other", id, "list")).status, 403);
  const list = await (await read("owner", id, "list")).json();
  assert.equal(list.length, 1);
  assert.deepEqual(Object.keys(list[0]).sort(), ["expires", "id"]);
  assert.equal((await read("owner", id, "delete")).status, 404);
  for (const name of ["patch.blocked", "patch.failure", "network.pressure"]) {
    const data = cases.find((c) => c[0] === name + ".zip")[1];
    const grant = await (await issue(data, name)).json();
    assert.equal((await post("reports", data, grant.upload)).status, 201);
    const sealed = await (await read("owner", grant.id)).text();
    const docs = await openReport(
      sealed,
      owner.privateKey,
      grant.id,
      release,
      "test",
    );
    assert.equal(docs["manifest.json"].schema, 3);
    assert.equal(docs["manifest.json"].family, name);
    assert.equal(
      (await post("delete", { id: grant.id }, grant.receipt)).status,
      200,
    );
    assert.equal((await read("owner", grant.id)).status, 404);
  }
  assert.deepEqual(Buffer.from(plaintext), raw);
  const wrong = await generateKeyPair("RSA-OAEP-256");
  await assert.rejects(compactDecrypt(text, wrong.privateKey));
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
  assert.equal((await post("delete", { id }, receipt)).status, 200);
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
  const sealed = await (await read("owner", ref)).text();
  assert.equal(
    (await openReport(sealed, owner.privateKey, ref, release, "test"))[
      "fault.json"
    ].win32,
    32,
  );
  assert.equal((await post("delete", { id: ref }, fresh.receipt)).status, 200);
  assert.equal((await read("owner", ref)).status, 404);
  assert.equal((await issue(raw, family, { nonce })).status, 409);
  const k = await (await issue(raw)).json();
  assert.equal((await post("reports", raw, k.upload)).status, 201);
  await db
    .prepare("UPDATE reports SET expires=0,purge=0 WHERE id=?")
    .bind(k.id)
    .run();
  assert.equal((await read("owner", k.id)).status, 404);
  await ingress.scheduled();
  assert.equal((await bucket.list()).objects.length, 0);
  // Use the real Go queue and HTTP client against the isolated Worker.
  // Match the manual ZIP ID to the owner-only read and decrypted object.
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
      );
      const ack = await response.json();
      if (route === "/v2/reports") {
        assert.equal(response.status, 201);
        const ownerResponse = await read("owner", ack.id);
        assert.equal(ownerResponse.status, 200);
        const result = await openReport(
          await ownerResponse.text(),
          owner.privateKey,
          ack.id,
          release,
          "test",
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
  await db.prepare("UPDATE budget SET used=1000").run();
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
