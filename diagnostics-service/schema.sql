CREATE TABLE reports (
 id TEXT PRIMARY KEY, upload TEXT UNIQUE, receipt TEXT NOT NULL,
 state TEXT NOT NULL, family TEXT, release TEXT, digest TEXT, size INTEGER,
 expires INTEGER NOT NULL, purge INTEGER NOT NULL, object_key TEXT UNIQUE NOT NULL
);
CREATE INDEX expiry ON reports(purge);
CREATE INDEX ready ON reports(state,expires);
CREATE TABLE budget (slot TEXT PRIMARY KEY, used INTEGER NOT NULL);
CREATE TABLE audit (at INTEGER, action TEXT, ref TEXT, expires INTEGER);
CREATE INDEX audit_expiry ON audit(expires);
