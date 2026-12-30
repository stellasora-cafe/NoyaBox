import { now } from "./shared.js";
const day = 86400;
const MiB = 1024 * 1024;
// Independent UTC-day pools. Byte limits apply to verified ZIPs before R2
// writes, so small reports need not be charged at the 64 KiB maximum.
export const channels = {
  manual: { grants: 17000, reports: 13000, bytes: 128 * MiB },
  automatic: { grants: 10000, reports: 7500, bytes: 72 * MiB },
  daily: { grants: 7000, reports: 5500, bytes: 56 * MiB },
};
// 288 runs/day. A full pass stays below 200 D1 calls and 400 R2 ops.
export const cleanupLimit = 192;

// An operator sharing the account can reduce or pause any one pool.
// Overriding one pool cannot borrow another pool's allowance.
export function limitsFor(env, channel) {
  const scale = env[channel.toUpperCase() + "_PERCENT"] ?? "100";
  if (typeof scale !== "string" || !/^(?:[1-9]?\d|100)$/.test(scale))
    return null;
  const { grants, reports, bytes } = channels[channel];
  const reduce = (n) => Math.floor((n * Number(scale)) / 100);
  return {
    grants: reduce(grants),
    reports: reduce(reports),
    bytes: reduce(bytes),
  };
}

export async function spend(
  db,
  kind,
  limit,
  amount = 1,
  today = Math.floor(now() / day),
) {
  if (!Number.isSafeInteger(amount) || amount < 1 || amount > limit)
    return false;
  return await db
    .prepare(
      "INSERT INTO budget(slot,used) VALUES(?,?) ON CONFLICT(slot) DO UPDATE SET used=used+excluded.used WHERE used<=? RETURNING used",
    )
    .bind(today + kind, amount, limit - amount)
    .first();
}

export async function grantBudget(env, channel, size) {
  const db = env.DB,
    limits = limitsFor(env, channel),
    t = now(),
    today = Math.floor(t / day);
  if (!limits) return 503;
  if (!limits.grants) return 429;
  // Apply backpressure on stalled expiry cleanup. Keep status and deletion live.
  if (
    await db
      .prepare(
        "SELECT 1 FROM reports WHERE state IN ('ready','deleting') AND expires<=? LIMIT 1",
      )
      .bind(t - day)
      .first()
  )
    return 503;
  // Skip obviously unusable tickets. Upload checks are still authoritative
  // under races and across a UTC rollover.
  if (
    await db
      .prepare(
        "SELECT 1 FROM budget WHERE (slot=? AND used>=?) OR (slot=? AND used>?)",
      )
      .bind(
        today + channel + ".reports",
        limits.reports,
        today + channel + ".bytes",
        limits.bytes - size,
      )
      .first()
  )
    return 429;
  return (await spend(db, channel + ".grants", limits.grants, 1, today))
    ? 0
    : 429;
}
