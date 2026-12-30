// Owner-side tool. Only historical JWE reports need a local private key.
// Never pass a login token or private key on the command line.
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { compactDecrypt, importPKCS8 } from "jose";
import { verifyStored } from "./zip.js";
import { validID, now, read } from "./shared.js";
export async function openReport(token, key, id, release, kid) {
  if (token.length > 32768 || !validID(id)) throw Error();
  const { plaintext, protectedHeader: h } = await compactDecrypt(token, key, {
    keyManagementAlgorithms: ["RSA-OAEP-256"],
    contentEncryptionAlgorithms: ["A256GCM"],
  });
  if (
    h.id !== id ||
    h.kid !== kid ||
    h.schema !== 2 ||
    !Number.isSafeInteger(h.expires) ||
    h.expires <= now()
  )
    throw Error();
  if (plaintext.length > 16384) throw Error();
  const docs = verifyStored(plaintext);
  if (docs["manifest.json"].release !== release) throw Error();
  return docs;
}
async function run() {
  const [origin, id, release, kid] = process.argv.slice(2);
  if (
    process.argv.length > 6 ||
    Boolean(release) !== Boolean(kid) ||
    !process.stdout.isTTY ||
    !/^https:\/\/[a-z0-9.-]+$/.test(origin) ||
    (id && !validID(id))
  )
    throw Error();
  const jwt = execFileSync(
    "cloudflared",
    ["access", "token", "-app=" + origin],
    { stdio: ["ignore", "pipe", "ignore"], encoding: "utf8" },
  ).trim();
  const r = await fetch(
    origin + (!id ? "/list" : release ? "/read" : "/read-plain"),
    {
      method: "POST",
      redirect: "error",
      headers: { "cf-access-token": jwt, "content-type": "application/json" },
      body: JSON.stringify(id ? { id } : {}),
    },
  );
  if (!r.ok) throw Error();
  if (!id) {
    for (const item of await r.json())
      if (validID(item.id) && Number.isSafeInteger(item.expires))
        console.log(item.id, new Date(item.expires * 1000).toISOString());
    return;
  }
  if (!release) {
    if (r.headers.get("Content-Type") !== "application/zip") throw Error();
    const bytes = await read(r, 65536);
    console.log(JSON.stringify(verifyStored(bytes), null, 2));
    return;
  }
  if (process.stdin.isTTY) throw Error();
  const key = await importPKCS8(readFileSync(0, "utf8"), "RSA-OAEP-256");
  console.log(
    JSON.stringify(
      await openReport(
        new TextDecoder().decode(await read(r, 32768)),
        key,
        id,
        release,
        kid,
      ),
      null,
      2,
    ),
  );
}
if (import.meta.main)
  run().catch(() => {
    console.error("Access, validation or decryption failed");
    process.exitCode = 1;
  });
