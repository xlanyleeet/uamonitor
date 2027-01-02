-- One row per confirmed outage. It is also the outbox of the Discord alerts.
CREATE TABLE outages (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 server_id integer NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
 reason text NOT NULL,
 started_at timestamptz NOT NULL DEFAULT now(),
 ended_at timestamptz,
 down_notified_at timestamptz,
 up_notified_at timestamptz,
 attempts integer NOT NULL DEFAULT 0,
 next_attempt timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX outages_open ON outages(server_id) WHERE ended_at IS NULL;
CREATE INDEX outages_server ON outages(server_id, started_at DESC);
CREATE INDEX outages_undelivered ON outages(next_attempt) WHERE up_notified_at IS NULL;
