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
// These are independent categories, never an inventory. Empty strings and 0
// mean unavailable. Accept only canonical labels and integer band indices.
export function sampleValues({ gpu, cpu, ram, vram }) {
  const values = [];
  for (const [key, name] of [
    ["gpu", gpu],
    ["cpu", cpu],
  ]) {
    if (name === "") continue;
    if (!labels[key].has(name)) return null;
    values.push([key, name]);
  }
  for (const [key, index] of [
    ["ram", ram],
    ["vram", vram],
  ]) {
    if (!Number.isInteger(index) || index < 0 || index > labels[key].size)
      return null;
    if (index) values.push([key, [...labels[key]][index - 1]]);
  }
  return values.length ? values : null;
}

// Only a nonce proof and a coarse expiry survive. A random, per-attempt
// claim gates every mutation in this D1 transaction, and is cleared before
// commit. Even a retry with changed values cannot cast a second vote.
export async function contribute(db, proof, expiry, values) {
  const claim = crypto.randomUUID();
  const gate = "EXISTS(SELECT 1 FROM hardware_dedup WHERE proof=? AND claim=?)";
  const statements = [
    db
      .prepare("INSERT OR IGNORE INTO hardware_dedup VALUES(?,?,?)")
      .bind(proof, expiry, claim),
    ...values.map(([dimension, label]) =>
      db
        .prepare(
          `INSERT INTO hardware_opt_ins(dimension,label,samples) SELECT ?,?,1 WHERE ${gate}
        ON CONFLICT(dimension,label) DO UPDATE SET samples=samples+1`,
        )
        .bind(dimension, label, proof, claim),
    ),
    db
      .prepare(
        `INSERT INTO hardware_opt_in_batch(slot,n) SELECT 1,1 WHERE ${gate}
        ON CONFLICT(slot) DO UPDATE SET n=(n+1)%?`,
      )
      .bind(proof, claim, batch),
    db
      .prepare(
        `UPDATE hardware_opt_ins SET shown=samples-samples%?
        WHERE (SELECT n FROM hardware_opt_in_batch WHERE slot=1)=0 AND ${gate}
          AND samples>=? AND samples-shown>=?`,
      )
      .bind(step, proof, claim, minimum, step),
    db
      .prepare("UPDATE hardware_dedup SET claim=NULL WHERE proof=? AND claim=?")
      .bind(proof, claim),
  ];
  await db.batch(statements);
}

export async function leaderboard(db, optIns = false) {
  const { results } = await db
    .prepare(
      optIns
        ? "SELECT dimension,label,shown FROM hardware_opt_ins WHERE shown>=? ORDER BY shown DESC,label ASC"
        : "SELECT dimension,label,shown FROM hardware WHERE shown>=? ORDER BY shown DESC,label ASC",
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
  if (optIns)
    return { version: 2, unit: "opt_ins", minimum, step, batch, rows };
  return { version: 1, unit: "fault_reports", minimum, step, batch, rows };
}
