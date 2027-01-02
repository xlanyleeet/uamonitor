-- Administrators added in the panel. Main administrators stay in UM_ADMIN_DISCORD_IDS.
CREATE TABLE admins (
 discord_id text PRIMARY KEY CHECK (discord_id ~ '^[0-9]{5,20}$'),
 added_by text NOT NULL,
 added_at timestamptz NOT NULL DEFAULT now()
);
