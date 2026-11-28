-- a title can be in several collections
CREATE TABLE title_collections (
	title_id INTEGER NOT NULL REFERENCES titles(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	PRIMARY KEY (title_id, name)
);
INSERT INTO title_collections(title_id, name) SELECT id, trim(collection) FROM titles WHERE collection IS NOT NULL AND trim(collection) <> '';
ALTER TABLE titles DROP COLUMN collection;
