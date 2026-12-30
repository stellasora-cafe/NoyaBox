import {
  now,
  response,
  random,
  hash,
  validID,
  read,
  fields,
  objectDays,
  plainKey,
} from "./shared.js";
import { verify } from "./zip.js";

import { contribute, sampleValues } from "./hardware.js";
const day = 86400;
// Only a new combined opt-in can mint this capability. Never repurpose a
// legacy diagnosis-only token, even for the same release and ZIP bytes.
const ticket = (token, schema) =>
  hash("NoyaBox/grant/" + (schema === 4 ? 7 : 6) + "/0/" + token);
const confirmation = (id, receipt) =>
  hash("NoyaBox/removed/" + id + "/" + receipt);
async function spend(db, kind, limit) {
  return await db
    .prepare(
      "INSERT INTO budget VALUES(?,1) ON CONFLICT(slot) DO UPDATE SET used=used+1 WHERE used<? RETURNING used",
    )
    .bind(Math.floor(now() / day) + kind, limit)
    .first();
}
async function hardware(req, e) {
  if (req.headers.has("Authorization")) return response(403);
  const payload = await fields(
    req,
    "cpu,day,gpu,nonce,policy,ram,release,vram",
  );
  const today = Math.floor(now() / day);
  const { nonce, policy, release } = payload;
  if (
    policy !== 6 ||
    release !== e.RELEASE ||
    !/^v\d{1,4}\.\d{1,4}\.\d{1,4}$/.test(release) ||
    typeof nonce !== "string" ||
    !/^[a-f0-9]{64}$/.test(nonce) ||
    ![today, today - 1].includes(payload.day)
  )
    return response(422);
  const values = sampleValues(payload);
  if (!values) return response(422);
  if (!(await spend(e.DB, "optin", 2000))) return response(429);
  const proof = await hash("NoyaBox/opt-in/3/" + nonce);
  await contribute(e.DB, proof, (payload.day + 2) * day, values);
  return response(200, { state: "accepted" });
}
async function issue(req, e) {
  const input = await fields(
    req,
    "family,nonce,policy,release,schema,sha256,size,stats",
    "family,policy,release,schema,sha256,size,stats",
  );
  const { family, nonce, policy, release, schema, sha256, size, stats } = input;
  if (
    stats !== 0 ||
    !(
      (policy === 6 &&
        schema === 3 &&
        typeof nonce === "string" &&
        /^[0-9a-f]{64}$/.test(nonce)) ||
      (policy === 7 && (schema === 3 || schema === 4) && nonce === undefined)
    ) ||
    release !== e.RELEASE ||
    !/^v\d{1,4}\.\d{1,4}\.\d{1,4}$/.test(release) ||
    ![
      "app.update",
      "game.transfer",
      "patch.blocked",
      "patch.failure",
      "network.pressure",
      ...(schema === 4 ? ["operation.failure", "application.log"] : []),
    ].includes(family) ||
    typeof sha256 !== "string" ||
    !/^[0-9a-f]{64}$/.test(sha256) ||
    !Number.isInteger(size) ||
    size < 512 ||
    size > (schema === 4 ? 65536 : 16384)
  )
    return response(422);
  if (!(await spend(e.DB, "grant", 1000))) return response(429);
  // New clients cannot propose an identifier. The PK is the arbiter even
  // during simultaneous grants. Never update a conflicting reservation.
  if (policy === 7) {
    for (let attempt = 0; attempt < 3; attempt++) {
      const id = random(16),
        upload = random(32),
        receipt = random(32),
        until = now() + 120;
      const row = await e.DB.prepare(
        "INSERT INTO reports VALUES(?,?,?,'issued',?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING RETURNING id",
      )
        .bind(
          id,
          await ticket(upload, schema),
          await hash(receipt),
          family,
          release,
          sha256,
          size,
          until,
          until,
          "v5/" + random(24),
        )
        .first();
      if (row) return response(201, { id: row.id, upload, receipt, ttl: 120 });
    }
    return response(503);
  }
  // Legacy policy 6 only.
  // Public ID is a commitment, not client-selected input. An Issue link
  // alone cannot reserve a future report or acquire a receipt. The nonce
  // never goes into D1, R2, the ZIP, the response or any log.
  const id = (await hash("NoyaBox/issue/v1/" + nonce)).slice(0, 32),
    upload = random(32),
    receipt = random(32);
  // A lost grant response can be retried with the same reference after
  // the unused ticket expires. Never replace a claimed or delivered report.
  const created = await e.DB.prepare(
    `INSERT INTO reports VALUES(?,?,?,'issued',?,?,?,?,?,?,?)
    ON CONFLICT(id) DO UPDATE SET upload=excluded.upload,receipt=excluded.receipt,
      expires=excluded.expires,purge=excluded.purge,object_key=excluded.object_key
    WHERE reports.state='issued' AND reports.object_key GLOB 'v5/*' AND reports.expires<=? AND reports.digest=excluded.digest
      AND reports.family=excluded.family AND reports.release=excluded.release AND reports.size=excluded.size
    RETURNING id`,
  )
    .bind(
      id,
      await ticket(upload, schema),
      await hash(receipt),
      family,
      release,
      sha256,
      size,
      now() + 120,
      now() + 120,
      "v5/" + random(24),
      now(),
    )
    .first();
  if (!created) return response(409);
  return response(201, { id, upload, receipt, ttl: 120 });
}
async function upload(req, e, token) {
  const db = e.DB;
  let schema = 4;
  const claim = async () =>
    db
      .prepare(
        "UPDATE reports SET state='checking',upload=NULL,purge=? WHERE upload=? AND state='issued' AND object_key GLOB 'v5/*' AND expires>? AND release=? RETURNING *",
      )
      .bind(now() + 300, await ticket(token, schema), now(), e.RELEASE)
      .first();
  let record = await claim();
  if (!record) {
    schema = 3;
    record = await claim();
  }
  if (!record || !plainKey.test(record.object_key)) return response(403);
  const { id, size, digest, family, release, object_key: key } = record;
  await db
    .prepare(
      "UPDATE reports SET digest=NULL,family=CASE WHEN family='application.log' THEN family ELSE NULL END,release=NULL,size=NULL WHERE id=? AND object_key=?",
    )
    .bind(id, key)
    .run();
  let stored = false;
  try {
    if (family === "application.log" && !(await spend(db, "daily", 125)))
      return response(429);
    if (!(await spend(db, "body", 250))) return response(429);
    let data;
    try {
      const body = await read(req, size);
      if (body.length !== size || (await hash(body)) !== digest)
        return response(422);
      data = verify(body, release, family, schema);
    } catch {
      return response(422);
    }
    const expiry = now() + 30 * day;
    // A deletion can win during any await. Never publish bytes before the CAS.
    const started = await db
      .prepare(
        "UPDATE reports SET state='storing',purge=? WHERE id=? AND object_key=? AND state='checking'",
      )
      .bind(now() + 300, id, key)
      .run();
    if (!started.meta.changes) return response(409);
    if (
      !(await e.REPORTS.put(key, data, {
        onlyIf: { etagDoesNotMatch: "*" },
        httpMetadata: {
          contentType: "application/zip",
          cacheControl: "private, no-store",
        },
      }))
    )
      return response(409);
    // A fault never contributes a hardware sample, including after retries.
    stored =
      (
        await db
          .prepare(
            "UPDATE reports SET state='ready',expires=?,purge=? WHERE id=? AND object_key=? AND state='storing'",
          )
          .bind(expiry, expiry, id, key)
          .run()
      ).meta.changes === 1;
    return stored
      ? response(201, { id, state: "ready", expires: expiry })
      : response(409);
  } finally {
    if (!stored) {
      const row = await db
        .prepare(
          "UPDATE reports SET state='deleting',purge=? WHERE id=? AND object_key=? AND state IN ('checking','storing') RETURNING id",
        )
        .bind(now() + 300, id, key)
        .first();
      if (
        row ||
        !(await db
          .prepare(
            "SELECT id FROM reports WHERE id=? AND object_key=? AND state='ready'",
          )
          .bind(id, key)
          .first())
      )
        await e.REPORTS.delete(key);
    }
  }
}
async function purge(e, r) {
  await e.REPORTS.delete(r.object_key);
  if (await e.REPORTS.head(r.object_key)) return false;
  const t = now();
  // No membership ledger and no report row after cleanup. A blinded proof
  // lets a client recover a lost deletion acknowledgement for at most 24 h.
  const commands = [
    e.DB.prepare("UPDATE audit SET ref='-' WHERE ref=?").bind(await hash(r.id)),
  ];
  if (r.receipt && Number.isSafeInteger(r.expires) && r.expires > t)
    commands.push(
      e.DB.prepare(
        "INSERT OR IGNORE INTO confirmations SELECT ?,? FROM reports WHERE id=? AND object_key=? AND state='deleting' AND purge<=?",
      ).bind(
        await confirmation(r.id, r.receipt),
        Math.min(t + day, r.expires),
        r.id,
        r.object_key,
        t,
      ),
    );
  commands.push(
    e.DB.prepare(
      "DELETE FROM reports WHERE id=? AND object_key=? AND state='deleting' AND purge<=?",
    ).bind(r.id, r.object_key, t),
  );
  return (await e.DB.batch(commands)).at(-1).meta.changes === 1;
}
async function manage(req, e, auth, remove) {
  const { id } = await fields(req, "id");
  if (!validID(id)) return response(403);
  let r = await e.DB.prepare(
    "SELECT state,expires,id,object_key,purge,receipt FROM reports WHERE id=? AND receipt=?",
  )
    .bind(id, auth)
    .first();
  if (!r) {
    const confirmed = await e.DB.prepare(
      "SELECT 1 FROM confirmations WHERE proof=? AND expires>?",
    )
      .bind(await confirmation(id, auth), now())
      .first();
    return confirmed ? response(200, { id, state: "deleted" }) : response(403);
  }
  if (remove && r.state !== "deleted") {
    if (r.state !== "deleting") {
      r = await e.DB.prepare(
        "UPDATE reports SET state='deleting',upload=NULL,purge=CASE WHEN state IN ('checking','storing') THEN ? ELSE ? END WHERE id=? AND receipt=? AND object_key=? AND state NOT IN ('deleted','deleting') RETURNING *",
      )
        .bind(now() + 300, now(), id, auth, r.object_key)
        .first();
      if (!r) return response(202, { state: "deleting" });
    }
    return (await purge(e, r))
      ? response(200, { id, state: "deleted" })
      : response(202, { id, state: "deleting" });
  }
  const state =
    r.state === "storing"
      ? "checking"
      : ["issued", "ready"].includes(r.state) &&
          (!Number.isSafeInteger(r.expires) ||
            r.expires <= now() ||
            r.expires > now() + objectDays(r.object_key) * day ||
            (r.state === "ready" && r.expires !== r.purge))
        ? "expired"
        : r.state;
  return response(200, {
    id,
    state,
    ...(state === "ready" ? { expires: r.expires } : {}),
  });
}
export default {
  async fetch(req, e) {
    try {
      const url = new URL(req.url);
      if (
        (req.method !== "POST" &&
          !(req.method === "HEAD" && url.pathname === "/v2/availability")) ||
        url.protocol !== "https:" ||
        url.host !== e.INGRESS ||
        url.search ||
        req.headers.has("Origin") ||
        req.headers.has("Cookie") ||
        req.headers.has("Content-Encoding")
      )
        return response(403);
      const route = url.pathname;
      if (route === "/v2/availability") {
        if (
          req.method !== "HEAD" ||
          req.headers.has("Authorization") ||
          req.body ||
          e.ENABLED !== "yes" ||
          !e.RELEASE ||
          !e.REPORTS ||
          !e.DB ||
          !(await e.LIMIT.limit({ key: "availability" })).success
        )
          return new Response(null, { status: 503 });
        // A reachable pre-migration D1 must not advertise the new policy.
        await e.DB.prepare(
          "SELECT hardware_opt_ins.shown,hardware_opt_in_batch.n,hardware_dedup.claim FROM hardware,hardware_batch,confirmations,hardware_opt_ins,hardware_opt_in_batch,hardware_dedup LIMIT 0",
        ).all();
        return new Response(null, {
          status: 204,
          headers: {
            "Cache-Control": "no-store",
            "Noyabox-Policy": "6",
            "Noyabox-Report-Schema": "4",
            "Noyabox-Report-Policy": "7",
            "Noyabox-Daily-Log": "1",
            "Noyabox-Storage-Format": "zip-1",
            "Noyabox-Retention-Days": "30",
            "Noyabox-Hardware": "3",
            "Noyabox-Reference": "1",
            "Noyabox-Release": e.RELEASE,
          },
        });
      }
      const body = route === "/v2/reports";
      if (
        req.headers.get("Content-Type") !==
        (body ? "application/zip" : "application/json")
      )
        return response(415);
      const manageRoute = ["/v2/delete", "/v2/status"].includes(route);
      if (!manageRoute && e.ENABLED !== "yes") return response(503);
      if (
        !(
          await e.LIMIT.limit({
            key: manageRoute
              ? route
              : route === "/v2/hardware"
                ? "optin"
                : route === "/v2/grants"
                  ? "grants"
                  : "reports",
          })
        ).success
      )
        return response(429);
      if (route === "/v2/hardware") return await hardware(req, e);
      if (route === "/v2/grants") return await issue(req, e);
      const auth = /^Bearer ([0-9a-f]{64})$/.exec(
        req.headers.get("Authorization") || "",
      );
      if (!auth) return response(403);
      const token = auth[1];
      if (manageRoute)
        return await manage(req, e, await hash(token), route === "/v2/delete");
      if (body) return await upload(req, e, token);
      return response(404);
    } catch {
      return response(400);
    }
  },
  async scheduled(_, e) {
    const t = now(),
      db = e.DB;
    await db.batch([
      db
        .prepare(
          "DELETE FROM reports WHERE state IN ('deleted','issued') AND purge<=?",
        )
        .bind(t),
      db.prepare("DELETE FROM audit WHERE expires<=?").bind(t),
      db.prepare("DELETE FROM confirmations WHERE expires<=?").bind(t),
      db
        .prepare("DELETE FROM budget WHERE slot<?")
        .bind(String(Math.floor(t / day) - 1)),
    ]);
    const rows = await db
      .prepare(
        "UPDATE reports SET state='deleting',upload=NULL,purge=? WHERE id IN (SELECT id FROM reports WHERE (purge<=? AND state IN ('checking','storing','ready','deleting')) OR (state='ready' AND expires<=?) ORDER BY purge LIMIT 12) RETURNING *",
      )
      .bind(t, t, t)
      .all();
    let failed = false;
    for (const r of rows.results) {
      try {
        await purge(e, r);
      } catch {
        failed = true;
      }
    }
    if (
      await db
        .prepare(
          "SELECT 1 FROM sqlite_master WHERE type='table' AND name='hardware_dedup'",
        )
        .first()
    )
      await db
        .prepare("DELETE FROM hardware_dedup WHERE expires<=?")
        .bind(t)
        .run();
    if (failed) throw Error("cleanup incomplete");
  },
};
