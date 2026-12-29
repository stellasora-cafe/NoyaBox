// Owner-side tool only. Only the public encryption key goes into a Worker.
// Never pass a login token or private key on the command line.
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { compactDecrypt, importPKCS8 } from "jose";
import { verify } from "./zip.js";
import { validID, now } from "./shared.js";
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
  const data = Buffer.from(plaintext);
  // Check the same container before displaying data. Never extract to disk.
  const family = JSON.parse(
    data.toString("ascii", 43, 43 + data.readUInt32LE(18)),
  ).family;
  verify(data, release, family);
  let p = 0;
  const docs = {};
  for (let i = 0; i < 5; i++) {
    const n = data.readUInt32LE(p + 18),
      k = data.readUInt16LE(p + 26);
    p += 30;
    const name = data.toString("ascii", p, p + k);
    p += k;
    docs[name] = JSON.parse(data.toString("ascii", p, p + n));
    p += n;
  }
  return docs;
}
async function run() {
  const [origin, id, release, kid] = process.argv.slice(2);
  if (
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
  const r = await fetch(origin + (id ? "/read" : "/list"), {
    method: "POST",
    redirect: "error",
    headers: { "cf-access-token": jwt, "content-type": "application/json" },
    body: JSON.stringify(id ? { id } : {}),
  });
  if (!r.ok) throw Error();
  if (!id) {
    for (const item of await r.json())
      if (validID(item.id) && Number.isSafeInteger(item.expires))
        console.log(item.id, new Date(item.expires * 1000).toISOString());
    return;
  }
  if (process.stdin.isTTY) throw Error();
  const key = await importPKCS8(readFileSync(0, "utf8"), "RSA-OAEP-256");
  console.log(
    JSON.stringify(
      await openReport(await r.text(), key, id, release, kid),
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
