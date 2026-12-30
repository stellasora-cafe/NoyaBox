// Independent Access application. Never expose this service on the intake host.
import { createRemoteJWKSet, jwtVerify } from "jose";
import {
  now,
  response,
  fields,
  validID,
  hash,
  plainKey,
  sealedKey,
} from "./shared.js";
import { leaderboard } from "./hardware.js";
import { verifyStored } from "./zip.js";
const keys = new Map();
// D1's LIKE is case insensitive. Reject any unknown or malformed generation.
const visible = `state='ready' AND typeof(expires)='integer' AND typeof(purge)='integer'
 AND expires=purge AND expires>? AND expires<=?+CASE
 WHEN length(object_key)=51 AND substr(object_key,1,3) IN ('v4/','v5/')
   AND substr(object_key,4) NOT GLOB '*[^0-9a-f]*' THEN 2592000
 WHEN length(object_key)=48 AND object_key NOT GLOB '*[^0-9a-f]*' THEN 604800
 ELSE 0 END`;
export default {
  async fetch(req, e) {
    try {
      const url = new URL(req.url);
      if (
        url.protocol !== "https:" ||
        url.host !== e.ADMIN ||
        url.search ||
        req.method !== "POST" ||
        req.headers.has("Origin") ||
        req.headers.get("Content-Type") !== "application/json" ||
        !e.OWNER_SUB ||
        !e.AUD ||
        !/^https:\/\/[a-z0-9-]+\.cloudflareaccess\.com$/.test(e.ISSUER)
      )
        return response(403);
      if (!keys.has(e.ISSUER))
        keys.set(
          e.ISSUER,
          createRemoteJWKSet(new URL(e.ISSUER + "/cdn-cgi/access/certs")),
        );
      const certs = keys.get(e.ISSUER);
      await jwtVerify(req.headers.get("Cf-Access-Jwt-Assertion") || "", certs, {
        algorithms: ["RS256"],
        issuer: e.ISSUER,
        audience: e.AUD,
        subject: e.OWNER_SUB,
        requiredClaims: ["exp", "iat"],
        maxTokenAge: "15m",
      });
      const list = url.pathname === "/list",
        optIns = url.pathname === "/hardware-opt-ins",
        hardware = optIns || url.pathname === "/hardware",
        plain = url.pathname === "/read-plain";
      if (!list && !hardware && !plain && url.pathname !== "/read")
        return response(404);
      const input = await fields(req, list || hardware ? "" : "id").catch(
        () => null,
      );
      if (!input || Array.isArray(input)) return response(400);
      const { id } = input;
      if (!list && !hardware && !validID(id)) return response(400);
      await e.DB.prepare(
        "INSERT INTO audit VALUES(?,?,CASE WHEN EXISTS (SELECT 1 FROM reports WHERE id=? AND state='ready') THEN ? ELSE '-' END,?)",
      )
        .bind(
          now(),
          list
            ? "list"
            : optIns
              ? "hardware-opt-ins"
              : hardware
                ? "hardware"
                : plain
                  ? "read-plain"
                  : "read",
          id ?? null,
          list || hardware ? "-" : await hash(id),
          now() + 2592000,
        )
        .run();
      if (hardware) return response(200, await leaderboard(e.DB, optIns));
      const t = now();
      if (list)
        return response(
          200,
          (
            await e.DB.prepare(
              `SELECT id,expires FROM reports WHERE ${visible} ORDER BY expires DESC LIMIT 8000`,
            )
              .bind(t, t)
              .all()
          ).results.filter((r) => r.expires > now()),
        );
      const r = await e.DB.prepare(
        `SELECT object_key,expires FROM reports WHERE id=? AND ${visible}`,
      )
        .bind(id, t, t)
        .first();
      if (!r || !(plain ? plainKey : sealedKey).test(r.object_key))
        return response(404);
      const obj = await e.REPORTS.get(r.object_key);
      if (!obj || obj.size < 1 || obj.size > (plain ? 65536 : 32768))
        return response(404);
      let bytes;
      try {
        bytes = new Uint8Array(await obj.arrayBuffer());
        if (bytes.length !== obj.size) return response(404);
        if (plain) {
          if (obj.httpMetadata?.contentType !== "application/zip")
            return response(404);
          verifyStored(bytes);
        } else if (
          !/^[A-Za-z0-9_-]+\.([A-Za-z0-9_-]+\.){3}[A-Za-z0-9_-]+$/.test(
            new TextDecoder().decode(bytes),
          )
        )
          return response(404);
      } catch {
        return response(404);
      }
      // Buffer and validate before the last read: deletion or expiry during
      // object I/O must take effect before any byte reaches the response.
      const end = now();
      if (
        !(await e.DB.prepare(
          `SELECT id FROM reports WHERE id=? AND object_key=? AND expires=? AND ${visible}`,
        )
          .bind(id, r.object_key, r.expires, end, end)
          .first()) ||
        r.expires <= now()
      )
        return response(404);
      return new Response(bytes, {
        headers: {
          "Cache-Control": "private, no-store",
          "Content-Type": plain ? "application/zip" : "application/jose",
          "X-Content-Type-Options": "nosniff",
        },
      });
    } catch {
      return response(403);
    }
  },
};
