// Only canonical catalogue entries and fixed bands can become lifetime keys.
// There is deliberately no join key, time axis, device or per-report event.
import models from "../internal/diagnostics/models.json" with { type: "json" };
const families = [
  "Intel Core i3",
  "Intel Core i5",
  "Intel Core i7",
  "Intel Core i9",
  "Intel Core Ultra",
  "AMD Ryzen 3",
  "AMD Ryzen 5",
  "AMD Ryzen 7",
  "AMD Ryzen 9",
  "AMD Ryzen AI",
];
const cpu = new Map(
  models.cpu.map((name) => [
    name,
    families.find((f) => name.startsWith(f + " ") || name.startsWith(f + "-")),
  ]),
);
const labels = {
  gpu: new Set(
    ["intel", "nvidia", "amd", "qualcomm"].flatMap((k) => models[k]),
  ),
  cpu: new Set(families),
  ram: new Set(["<=8 GiB", "8-16 GiB", "16-32 GiB", "32-64 GiB", ">64 GiB"]),
  vram: new Set([
    "<=2 GiB",
    "2-4 GiB",
    "4-8 GiB",
    "8-12 GiB",
    "12-16 GiB",
    ">16 GiB",
  ]),
};
const minimum = 10,
  step = 10,
  batch = 50;
function band(mib, limits, key) {
  if (!Number.isSafeInteger(mib) || mib <= 0) return;
  const i = limits.findIndex((n) => mib <= n * 1024);
  return [...labels[key]][i < 0 ? limits.length : i];
}
export function dimensions(system) {
  // At most one vote per dimension. No guessing from the first of multiple cards.
  const card =
    system.gpus[
      Number.isInteger(system.render_slot)
        ? system.render_slot
        : system.gpus.length === 1
          ? 0
          : -1
    ];
  const values = {
    gpu: card?.model,
    cpu: cpu.get(system.cpu.model),
    ram: band(system.ram_mib, [8, 16, 32, 64], "ram"),
    vram: band(card?.dedicated_mib, [2, 4, 8, 12, 16], "vram"),
  };
  return Object.entries(values).filter(([key, value]) =>
    labels[key].has(value),
  );
}

// D1 batch is transactional. Every statement is gated on the same still-live
// write claim as the final ready transition. Cancellation or replay contributes
// nothing. No separate ledger of samples or membership is kept.
export async function accept(db, id, key, expiry, values) {
  const claimed = "id=? AND object_key=? AND state='storing'";
  const gate = `EXISTS(SELECT 1 FROM reports WHERE ${claimed})`;
  const statements = values.map(([dimension, label]) =>
    db
      .prepare(
        `INSERT INTO hardware(dimension,label,samples) SELECT ?,?,1 WHERE ${gate}
 ON CONFLICT(dimension,label) DO UPDATE SET samples=samples+1`,
      )
      .bind(dimension, label, id, key),
  );
  if (values.length) {
    statements.push(
      db
        .prepare(
          `INSERT INTO hardware_batch(slot,n) SELECT 1,1 WHERE ${gate}
     ON CONFLICT(slot) DO UPDATE SET n=(n+1)%?`,
        )
        .bind(id, key, batch),
      db
        .prepare(
          `UPDATE hardware SET shown=samples-samples%?
    WHERE (SELECT n FROM hardware_batch WHERE slot=1)=0 AND ${gate}
    AND samples>=? AND samples-shown>=?`,
        )
        .bind(step, id, key, minimum, step),
    );
  }
  statements.push(
    db
      .prepare(
        `UPDATE reports SET state='ready',expires=?,purge=? WHERE ${claimed}`,
      )
      .bind(expiry, expiry, id, key),
  );
  return (await db.batch(statements)).at(-1).meta.changes === 1;
}

export async function leaderboard(db) {
  const { results } = await db
    .prepare(
      "SELECT dimension,label,shown FROM hardware WHERE shown>=? ORDER BY shown DESC,label ASC",
    )
    .bind(minimum)
    .all();
  const rows = [];
  for (const dimension of Object.keys(labels)) {
    const group = results.filter(
      (r) =>
        r.dimension === dimension &&
        labels[dimension].has(r.label) &&
        Number.isSafeInteger(r.shown) &&
        r.shown >= minimum &&
        r.shown % step === 0,
    );
    for (const { label, shown } of group.slice(0, 20))
      rows.push({ dimension, label, count: shown });
  }
  return { version: 1, unit: "fault_reports", minimum, step, batch, rows };
}
