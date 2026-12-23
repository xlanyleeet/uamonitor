ALTER TABLE applications DROP CONSTRAINT IF EXISTS applications_status_check;
ALTER TABLE applications ADD CONSTRAINT applications_status_check CHECK (status IN ('pending','approved','rejected','expired'));
UPDATE applications SET status='expired', decided_at=now() WHERE status='pending' AND created_at < now() - interval '30 days';
