-- Columns list filters compare (refactoring plan V2-P3B, bundle C). They are
-- copies of values in data, which stays the record of the row. All are
-- nullable and have no default, so no table is rewritten.
--
-- method_selector is the first four bytes of the input, NULL for a shorter
-- input, as the transaction filter matches a method. gas_used holds the
-- whole uint64 range; value is unbounded, since data holds any number.

-- Readers lock a view before its table. Taking the locks in the same order
-- keeps the migration from deadlocking with one that is still running.
LOCK TABLE exec_visible_transactions, exec_visible_receipts IN ACCESS EXCLUSIVE MODE;

ALTER TABLE transactions
    ADD COLUMN tx_type         integer,
    ADD COLUMN value           numeric,
    ADD COLUMN method_selector bytea;
ALTER TABLE receipts ADD COLUMN gas_used numeric(20,0);

-- A view's columns are fixed when it is created; the new ones go at the end.
CREATE OR REPLACE VIEW exec_visible_transactions AS
 SELECT t.* FROM transactions t WHERE t.block_number <= COALESCE(
  (SELECT visible_height FROM exec_control WHERE id),9223372036854775807);
CREATE OR REPLACE VIEW exec_visible_receipts AS
 SELECT r.* FROM receipts r WHERE r.block_number <= COALESCE(
  (SELECT visible_height FROM exec_control WHERE id),9223372036854775807);

-- Rows written before this migration have NULL columns, and NULL is also a
-- value of method_selector. filter_columns_pending records the highest
-- height of those rows (8 bytes, big endian): a filter may not read the
-- columns while it exists. Every later write fills them, so a database
-- without rows here gets no entry, and a cleared one loses it with meta.
-- Progress of an earlier filling (filter_columns_filled) no longer holds.
DELETE FROM meta WHERE name = 'filter_columns_filled';
INSERT INTO meta (name, value)
SELECT 'filter_columns_pending', int8send(h)
FROM (SELECT GREATEST(
    (SELECT max(block_number) FROM transactions),
    (SELECT max(block_number) FROM receipts)) AS h) AS old
WHERE h IS NOT NULL;
