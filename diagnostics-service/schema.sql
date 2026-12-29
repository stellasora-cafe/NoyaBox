CREATE TABLE reports (
 id TEXT PRIMARY KEY, upload TEXT UNIQUE, receipt TEXT NOT NULL,
 state TEXT NOT NULL, family TEXT, release TEXT, digest TEXT, size INTEGER,
 expires INTEGER NOT NULL, purge INTEGER NOT NULL, object_key TEXT UNIQUE NOT NULL
);
CREATE INDEX expiry ON reports(purge);
CREATE INDEX ready ON reports(state,expires);
CREATE INDEX IF NOT EXISTS reports_state_purge ON reports(state,purge);
CREATE TABLE budget (slot TEXT PRIMARY KEY, used INTEGER NOT NULL);
CREATE TABLE audit (at INTEGER, action TEXT, ref TEXT, expires INTEGER);
CREATE INDEX audit_expiry ON audit(expires);
CREATE TABLE hardware (
 dimension TEXT NOT NULL CHECK(dimension IN ('gpu','cpu','ram','vram')),
 label TEXT NOT NULL CHECK(length(label) BETWEEN 1 AND 64),
 samples INTEGER NOT NULL CHECK(samples>0),
 shown INTEGER NOT NULL DEFAULT 0 CHECK(shown>=0 AND shown<=samples AND shown%10=0),
 PRIMARY KEY(dimension,label)
) WITHOUT ROWID;
CREATE TABLE hardware_batch (slot INTEGER PRIMARY KEY CHECK(slot=1), n INTEGER NOT NULL CHECK(n BETWEEN 0 AND 49));
CREATE TABLE confirmations (proof TEXT PRIMARY KEY, expires INTEGER NOT NULL);
CREATE INDEX confirmations_expiry ON confirmations(expires);
CREATE INDEX audit_ref ON audit(ref);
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
