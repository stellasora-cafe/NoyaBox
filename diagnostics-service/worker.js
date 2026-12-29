import { CompactEncrypt, importSPKI } from "jose";
import {
  now,
  response,
  random,
  hash,
  validID,
  read,
  fields,
} from "./shared.js";
import { verify } from "./zip.js";

const day = 86400;
async function spend(db, kind, limit) {
  return await db
    .prepare(
      "INSERT INTO budget VALUES(?,1) ON CONFLICT(slot) DO UPDATE SET used=used+1 WHERE used<? RETURNING used",
    )
    .bind(Math.floor(now() / day) + kind, limit)
    .first();
}
async function issue(req, e) {
  const input = await fields(
    req,
    "family,policy,release,schema,sha256,size",
    "family,nonce,policy,release,schema,sha256,size",
  );
  const { family, nonce, policy, release, schema, sha256, size } = input;
  if (
    (nonce !== undefined &&
      (typeof nonce !== "string" || !/^[0-9a-f]{64}$/.test(nonce))) ||
    policy !== 3 ||
    schema !== 3 ||
    release !== e.RELEASE ||
    !/^v\d{1,4}\.\d{1,4}\.\d{1,4}$/.test(release) ||
    ![
      "app.update",
      "game.transfer",
      "patch.blocked",
      "patch.failure",
      "network.pressure",
    ].includes(family) ||
    typeof sha256 !== "string" ||
    !/^[0-9a-f]{64}$/.test(sha256) ||
    !Number.isInteger(size) ||
    size < 512 ||
    size > 16384
  )
    return response(422);
  if (!(await spend(e.DB, "grant", 1000))) return response(429);
  // Public ID is a commitment, not client-selected input. An Issue link
  // alone cannot reserve a future report or acquire a receipt. The nonce
  // never goes into D1, R2, the ZIP, the response or any log.
  const id =
      nonce === undefined
        ? random(16)
        : (await hash("NoyaBox/issue/v1/" + nonce)).slice(0, 32),
    upload = random(32),
    receipt = random(32);
  // A lost grant response can be retried with the same reference after
  // the unused ticket expires. Never replace a claimed or delivered report.
  const created = await e.DB.prepare(
    `INSERT INTO reports VALUES(?,?,?,'issued',?,?,?,?,?,?,?)
    ON CONFLICT(id) DO UPDATE SET upload=excluded.upload,receipt=excluded.receipt,
      expires=excluded.expires,purge=excluded.purge,object_key=excluded.object_key
    WHERE reports.state='issued' AND reports.expires<=? AND reports.digest=excluded.digest
      AND reports.family=excluded.family AND reports.release=excluded.release AND reports.size=excluded.size
    RETURNING id`,
  )
    .bind(
      id,
      await hash(upload),
      await hash(receipt),
      family,
      release,
      sha256,
      size,
      now() + 120,
      now() + 120,
      random(24),
      now(),
    )
    .first();
  if (!created) return response(409);
  return response(201, { id, upload, receipt, ttl: 120 });
}
async function upload(req, e, token) {
  const db = e.DB;
  const record = await db
    .prepare(
      "UPDATE reports SET state='checking',upload=NULL,purge=? WHERE upload=? AND state='issued' AND expires>? AND release=? RETURNING *",
    )
    .bind(now() + 300, token, now(), e.RELEASE)
    .first();
  if (!record) return response(403);
  const { id, size, digest, family, release, object_key: key } = record;
  await db
    .prepare(
      "UPDATE reports SET digest=NULL,family=NULL,release=NULL,size=NULL WHERE id=?",
    )
    .bind(id)
    .run();
  let stored = false;
  try {
    if (!(await spend(db, "body", 250))) return response(429);
    let data;
    try {
      const body = await read(req, size);
      if (body.length !== size || (await hash(body)) !== digest)
        return response(422);
      data = verify(body, release, family);
    } catch {
      return response(422);
    }
    const pub = await importSPKI(e.OWNER_SPKI, "RSA-OAEP-256");
    if (
      pub.algorithm.modulusLength < 3072 ||
      !/^[a-zA-Z0-9_-]{1,40}$/.test(e.KID ?? "")
    )
      throw Error();
    const expiry = now() + 7 * day;
    const sealed = await new CompactEncrypt(data)
      .setProtectedHeader({
        alg: "RSA-OAEP-256",
        enc: "A256GCM",
        kid: e.KID,
        id,
        expires: expiry,
        schema: 2,
      })
      .encrypt(pub);
    if (sealed.length > 32768) throw Error();
    // A deletion can win during any await. Never publish bytes before the CAS.
    const started = await db
      .prepare(
        "UPDATE reports SET state='storing',purge=? WHERE id=? AND state='checking'",
      )
      .bind(now() + 300, id)
      .run();
    if (!started.meta.changes) return response(409);
    if (
      !(await e.REPORTS.put(key, sealed, {
        onlyIf: { etagDoesNotMatch: "*" },
        httpMetadata: {
          contentType: "application/jose",
          cacheControl: "private, no-store",
        },
      }))
    )
      return response(409);
    stored = !!(
      await db
        .prepare(
          "UPDATE reports SET state='ready',expires=?,purge=? WHERE id=? AND state='storing'",
        )
        .bind(expiry, expiry, id)
        .run()
    ).meta.changes;
    return stored
      ? response(201, { id, state: "ready", expires: expiry })
      : response(409);
  } finally {
    if (!stored) {
      const row = await db
        .prepare(
          "UPDATE reports SET state='deleting',purge=? WHERE id=? AND state IN ('checking','storing') RETURNING id",
        )
        .bind(now() + 300, id)
        .first();
      if (
        row ||
        (await db
          .prepare("SELECT id FROM reports WHERE id=? AND state='deleting'")
          .bind(id)
          .first())
      )
        await e.REPORTS.delete(key);
    }
  }
}
async function purge(e, r) {
  await e.REPORTS.delete(r.object_key);
  if (await e.REPORTS.head(r.object_key)) return false;
  return !!(
    await e.DB.prepare(
      "UPDATE reports SET state='deleted',purge=?,upload=NULL,digest=NULL,family=NULL,size=NULL,release=NULL WHERE id=? AND state='deleting' AND purge<=?",
    )
      .bind(now() + day, r.id, now())
      .run()
  ).meta.changes;
}
async function manage(req, e, auth, remove) {
  const { id } = await fields(req, "id");
  if (!validID(id)) return response(403);
  let r = await e.DB.prepare(
    "SELECT state,expires,id,object_key,purge FROM reports WHERE id=? AND receipt=?",
  )
    .bind(id, auth)
    .first();
  if (!r) return response(403);
  if (remove && r.state !== "deleted") {
    if (r.state !== "deleting") {
      r = await e.DB.prepare(
        "UPDATE reports SET state='deleting',upload=NULL,purge=CASE WHEN state IN ('checking','storing') THEN ? ELSE ? END WHERE id=? AND state NOT IN ('deleted','deleting') RETURNING *",
      )
        .bind(now() + 300, now(), id)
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
      : r.state === "ready" && r.expires <= now()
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
          !e.OWNER_SPKI ||
          !e.KID ||
          !e.REPORTS ||
          !e.DB ||
          !(await e.LIMIT.limit({ key: "availability" })).success
        )
          return new Response(null, { status: 503 });
        return new Response(null, {
          status: 204,
          headers: {
            "Cache-Control": "no-store",
            "Noyabox-Policy": "3",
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
              : route === "/v2/grants"
                ? "grants"
                : "reports",
          })
        ).success
      )
        return response(429);
      if (route === "/v2/grants") return await issue(req, e);
      const auth = /^Bearer ([0-9a-f]{64})$/.exec(
        req.headers.get("Authorization") || "",
      );
      if (!auth) return response(403);
      const token = await hash(auth[1]);
      if (manageRoute)
        return await manage(req, e, token, route === "/v2/delete");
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
      db
        .prepare("DELETE FROM budget WHERE slot<?")
        .bind(String(Math.floor(t / day) - 1)),
    ]);
    const rows = await db
      .prepare(
        "UPDATE reports SET state='deleting',upload=NULL WHERE id IN (SELECT id FROM reports WHERE purge<=? AND state IN ('checking','storing','ready','deleting') ORDER BY purge LIMIT 12) RETURNING *",
      )
      .bind(t)
      .all();
    for (const r of rows.results) await purge(e, r);
  },
};
