-- One row per table: its name, its row count and a checksum that does not
-- depend on the order of the rows (the sum of 64 bits of each row's MD5). The
-- dump script saves this beside a dump and `zugzwang restore-check` runs it on
-- the restored database. The settings fix how a row is written as text.
SET timezone = 'UTC';
SET datestyle = 'ISO, YMD';
SET intervalstyle = 'postgres';
SET extra_float_digits = 1;
SET bytea_output = 'hex';
SELECT c.relname,
       (xpath('/row/n/text()', x.doc))[1]::text,
       (xpath('/row/s/text()', x.doc))[1]::text
FROM pg_class c
CROSS JOIN LATERAL (SELECT query_to_xml(format(
    'SELECT count(*) AS n, coalesce(sum((''x'' || left(md5(t::text), 16))::bit(64)::bigint), 0) AS s FROM public.%I t',
    c.relname), false, true, '') AS doc) x
WHERE c.relnamespace = 'public'::regnamespace AND c.relkind = 'r'
ORDER BY c.relname COLLATE "C";
