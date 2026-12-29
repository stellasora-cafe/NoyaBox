// Independent Access application. Never expose this service on the intake host.
import { createRemoteJWKSet, jwtVerify } from "jose";
import { now, response, fields, validID, hash } from "./shared.js";
const keys = new Map();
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
      const list = url.pathname === "/list";
      if (!list && url.pathname !== "/read") return response(404);
      const { id } = await fields(req, list ? "" : "id");
      if (!list && !validID(id)) return response(400);
      await e.DB.prepare("INSERT INTO audit VALUES(?,?,?,?)")
        .bind(
          now(),
          list ? "list" : "read",
          list ? "-" : await hash(id),
          now() + 2592000,
        )
        .run();
      if (list)
        return response(
          200,
          (
            await e.DB.prepare(
              "SELECT id,expires FROM reports WHERE state='ready' AND expires>? ORDER BY expires DESC LIMIT 2000",
            )
              .bind(now())
              .all()
          ).results,
        );
      const r = await e.DB.prepare(
        "SELECT object_key FROM reports WHERE id=? AND state='ready' AND expires>?",
      )
        .bind(id, now())
        .first();
      if (!r) return response(404);
      const obj = await e.REPORTS.get(r.object_key);
      if (
        !obj ||
        obj.size > 32768 ||
        !(await e.DB.prepare(
          "SELECT id FROM reports WHERE id=? AND state='ready' AND expires>?",
        )
          .bind(id, now())
          .first())
      )
        return response(404);
      return new Response(obj.body, {
        headers: {
          "Cache-Control": "private, no-store",
          "Content-Type": "application/jose",
          "X-Content-Type-Options": "nosniff",
        },
      });
    } catch {
      return response(403);
    }
  },
};
