-- Rebuild the log from observations made before outages were stored. Rows that have
-- already ended are marked as announced, so they never reach Discord.
INSERT INTO outages(server_id, reason, started_at, ended_at, down_notified_at, up_notified_at)
SELECT r.server_id, 'unknown', r.started_at, r.ended_at, r.ended_at, r.ended_at
FROM (
 SELECT server_id, min(date) AS started_at, next_online AS ended_at
 FROM (
  SELECT server_id, is_online, date,
         min(date) FILTER (WHERE is_online) OVER (
          PARTITION BY server_id ORDER BY date, id ROWS BETWEEN 1 FOLLOWING AND UNBOUNDED FOLLOWING
         ) AS next_online
  FROM statuses
 ) s
 WHERE NOT is_online
 GROUP BY server_id, next_online
) r
WHERE NOT EXISTS (
 SELECT 1 FROM outages o WHERE o.server_id = r.server_id
 AND o.started_at <= COALESCE(r.ended_at, 'infinity') AND COALESCE(o.ended_at, 'infinity') >= r.started_at
);
