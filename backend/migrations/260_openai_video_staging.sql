-- Additive only. Keep leases across restarts and binary rollback.
CREATE TABLE IF NOT EXISTS openai_video_files (
 id text PRIMARY KEY,
 object_key text NOT NULL UNIQUE,
 owner_mac bytea NOT NULL,
 user_mac bytea NOT NULL,
 size_bytes bigint NOT NULL CHECK (size_bytes > 0 AND size_bytes <= 33554432),
 state text NOT NULL CHECK (state IN ('pending','ready','deleted','purging')),
 created_at timestamptz NOT NULL DEFAULT now(),
 expires_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS openai_video_expiry ON openai_video_files (expires_at);
CREATE TABLE IF NOT EXISTS openai_video_leases (
 id text PRIMARY KEY,
 file_id text NOT NULL REFERENCES openai_video_files(id) ON DELETE CASCADE,
 expires_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS openai_video_lease_file ON openai_video_leases (file_id,expires_at);
CREATE TABLE IF NOT EXISTS openai_video_policy (
 singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
 enabled boolean NOT NULL
);
