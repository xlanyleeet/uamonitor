-- Anyone may name any address, so one pending application must not block the real owner.
DROP INDEX IF EXISTS applications_pending_address;
CREATE INDEX applications_pending_address ON applications(lower(host), port) WHERE status='pending';
-- Keep only hashes of access keys. Undelivered tokens stay readable until Discord confirms the message.
UPDATE applications SET request_key='sha256:'||encode(sha256(convert_to(request_key,'UTF8')),'hex') WHERE request_key NOT LIKE 'sha256:%';
UPDATE applications SET token='sha256:'||encode(sha256(convert_to(token,'UTF8')),'hex') WHERE token NOT LIKE 'sha256:%' AND (notified_at IS NOT NULL OR status<>'pending');
