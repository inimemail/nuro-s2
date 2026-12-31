-- 037 contained both directions. Restore only the forward schema.
CREATE TABLE IF NOT EXISTS ops_alert_silences (
    id BIGSERIAL PRIMARY KEY,
    rule_id BIGINT NOT NULL,
    platform VARCHAR(64) NOT NULL,
    group_id BIGINT,
    region VARCHAR(64),
    until TIMESTAMPTZ NOT NULL,
    reason TEXT,
    created_by BIGINT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_ops_alert_silences_lookup
    ON ops_alert_silences (rule_id, platform, group_id, region, until);

-- Do not mark this migration successful if an older installation already
-- has an incompatible relation or an unrelated index with the same name.
DO $check$
DECLARE
    target regclass := 'ops_alert_silences'::regclass;
BEGIN
    IF EXISTS (
        SELECT 1
        FROM (VALUES
            ('id', 'bigint', true),
            ('rule_id', 'bigint', true),
            ('platform', 'character varying(64)', true),
            ('group_id', 'bigint', false),
            ('region', 'character varying(64)', false),
            ('until', 'timestamp with time zone', true),
            ('reason', 'text', false),
            ('created_by', 'bigint', false),
            ('created_at', 'timestamp with time zone', true)
        ) AS required(col, typ, mandatory)
        LEFT JOIN pg_attribute a ON a.attrelid = target AND a.attname = required.col AND NOT a.attisdropped
        WHERE a.attnum IS NULL OR format_type(a.atttypid, a.atttypmod) <> required.typ
            OR a.attnotnull <> required.mandatory
            OR (required.col IN ('id', 'created_at') AND NOT a.atthasdef AND a.attidentity = '')
    ) OR NOT EXISTS (
        SELECT 1 FROM pg_index i JOIN pg_attribute a ON a.attrelid = target AND a.attname = 'id'
        WHERE i.indrelid = target AND i.indisprimary AND i.indnkeyatts = 1 AND i.indkey[0] = a.attnum
    ) OR NOT EXISTS (
        SELECT 1 FROM pg_index i
        JOIN pg_class c ON c.oid = i.indexrelid JOIN pg_am am ON am.oid = c.relam
        WHERE i.indrelid = target AND c.relname = 'idx_ops_alert_silences_lookup'
            AND am.amname = 'btree' AND i.indisvalid AND NOT i.indisunique
            AND i.indpred IS NULL AND i.indnkeyatts = 5
            AND ARRAY(SELECT a.attname::text FROM unnest(i.indkey) WITH ORDINALITY k(num, pos)
                      JOIN pg_attribute a ON a.attrelid = target AND a.attnum = k.num
                      WHERE k.pos <= 5 ORDER BY k.pos) = ARRAY['rule_id','platform','group_id','region','until']
    ) THEN
        RAISE EXCEPTION 'Incompatible ops_alert_silences schema or lookup index';
    END IF;
END
$check$;
