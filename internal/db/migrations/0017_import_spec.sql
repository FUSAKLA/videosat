-- The description of the import a title came from (the JSON of the importer's entry: names, year, links, the chosen and the refused
-- recordings), so a reimport searches the same way. NULL for titles made by hand or before this column.
ALTER TABLE titles ADD COLUMN import_spec TEXT;
