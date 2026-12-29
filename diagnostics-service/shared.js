export const now = () => Math.floor(Date.now() / 1000);
export const response = (status, body = {}) =>
  Response.json(body, {
    status,
    headers: {
      "Cache-Control": "private, no-store",
      "X-Content-Type-Options": "nosniff",
    },
  });
export const hex = (b) =>
  Array.from(new Uint8Array(b), (n) => n.toString(16).padStart(2, "0")).join(
    "",
  );
export const hash = async (b) =>
  hex(
    await crypto.subtle.digest(
      "SHA-256",
      typeof b === "string" ? new TextEncoder().encode(b) : b,
    ),
  );
export const random = (n) => hex(crypto.getRandomValues(new Uint8Array(n)));
export const validID = (id) =>
  typeof id === "string" && /^[a-f0-9]{32}$/.test(id);
export async function read(req, limit) {
  if (!req.body) throw Error("body");
  const n = Number(req.headers.get("Content-Length") ?? limit);
  if (!Number.isInteger(n) || n < 1 || n > limit) throw Error();
  const raw = new Uint8Array(n),
    r = req.body.getReader();
  let p = 0;
  while (true) {
    const { done, value } = await r.read();
    if (done) break;
    if (p + value.length > n) {
      await r.cancel();
      throw Error();
    }
    raw.set(value, p);
    p += value.length;
  }
  if (req.headers.has("Content-Length") && p !== n) throw Error("length");
  return raw.subarray(0, p);
}
export async function fields(req, keys, alternative) {
  const text = new TextDecoder().decode(await read(req, 256));
  const o = JSON.parse(text);
  if (
    !o ||
    typeof o !== "object" ||
    Array.isArray(o) ||
    ![keys, alternative].includes(Object.keys(o).sort().join(",")) ||
    JSON.stringify(o) !== text
  )
    throw Error("fields");
  return o;
}

// Only exact object names minted by the corresponding writer are readable.
export const plainKey = /^v5\/[0-9a-f]{48}$/;
export const sealedKey = /^(?:v4\/)?[0-9a-f]{48}$/;
export function objectDays(key) {
  if (plainKey.test(key)) return 30;
  if (!sealedKey.test(key)) return 0;
  return key.startsWith("v4/") ? 30 : 7;
}
