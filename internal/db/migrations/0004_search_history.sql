-- Search history (shared by the whole household): the last 50 successful queries.
CREATE TABLE search_history (
  norm    TEXT PRIMARY KEY,   -- query without diacritics and letter case (one record per query)
  q       TEXT NOT NULL,      -- the wording entered last
  used_at TEXT NOT NULL
);
CREATE INDEX ix_search_history_used ON search_history(used_at);
