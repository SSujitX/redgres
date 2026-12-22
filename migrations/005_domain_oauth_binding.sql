-- Pending OAuth flows live ten minutes; a flow started by an older build has no
-- browser binding and must be restarted.
DELETE FROM domain_oauth_pending;
ALTER TABLE domain_oauth_pending ADD COLUMN binding_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE domain_oauth_pending ADD COLUMN session_token_hash BLOB NOT NULL DEFAULT x'';
