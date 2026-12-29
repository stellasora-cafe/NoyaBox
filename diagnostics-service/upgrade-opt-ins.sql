CREATE TABLE IF NOT EXISTS hardware_opt_ins (
 dimension TEXT NOT NULL CHECK(dimension IN ('gpu','cpu','ram','vram')),
 label TEXT NOT NULL CHECK(length(label) BETWEEN 1 AND 64),
 samples INTEGER NOT NULL CHECK(samples>0),
 shown INTEGER NOT NULL DEFAULT 0 CHECK(shown>=0 AND shown<=samples AND shown%10=0),
 PRIMARY KEY(dimension,label)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS hardware_opt_in_batch (slot INTEGER PRIMARY KEY CHECK(slot=1), n INTEGER NOT NULL CHECK(n BETWEEN 0 AND 49));
CREATE TABLE IF NOT EXISTS hardware_dedup (
 proof TEXT PRIMARY KEY, expires INTEGER NOT NULL, claim TEXT
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS hardware_dedup_expiry ON hardware_dedup(expires);
