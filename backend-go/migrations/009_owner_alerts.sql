-- An owner's own Discord channel for outages of their servers. The webhook is a secret:
-- it is never sent back to a browser.
ALTER TABLE users ADD COLUMN alert_webhook text;
ALTER TABLE users ADD COLUMN alert_webhook_at timestamptz;
-- Discord no longer knows the webhook; it was removed and the owner has to add a new one.
ALTER TABLE users ADD COLUMN alert_rejected boolean NOT NULL DEFAULT false;
-- Delivery to owners is independent of the administrators' channel.
ALTER TABLE outages ADD COLUMN owner_down_at timestamptz;
ALTER TABLE outages ADD COLUMN owner_up_at timestamptz;
ALTER TABLE outages ADD COLUMN owner_attempts integer NOT NULL DEFAULT 0;
ALTER TABLE outages ADD COLUMN owner_next_attempt timestamptz NOT NULL DEFAULT now();
CREATE INDEX outages_ended ON outages(ended_at);
