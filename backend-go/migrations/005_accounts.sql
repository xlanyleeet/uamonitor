-- People who signed in with Discord. Sessions keep only a hash of the cookie.
CREATE TABLE users (
 discord_id text PRIMARY KEY CHECK (discord_id ~ '^[0-9]{5,20}$'),
 username text NOT NULL,
 display_name text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 last_login timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE sessions (
 token_hash text PRIMARY KEY,
 discord_id text NOT NULL REFERENCES users(discord_id) ON DELETE CASCADE,
 expires_at timestamptz NOT NULL
);
CREATE INDEX sessions_expiry ON sessions(expires_at);
-- No foreign key: an administrator may assign an owner who has not signed in yet.
ALTER TABLE servers ADD COLUMN owner_id text CHECK (owner_id ~ '^[0-9]{5,20}$');
ALTER TABLE servers ADD COLUMN hidden boolean NOT NULL DEFAULT false;
CREATE INDEX servers_owner ON servers(owner_id) WHERE owner_id IS NOT NULL;
ALTER TABLE applications ADD COLUMN owner_id text;
ALTER TABLE applications ADD COLUMN decided_by text;
CREATE INDEX applications_owner ON applications(owner_id, created_at DESC) WHERE owner_id IS NOT NULL;
