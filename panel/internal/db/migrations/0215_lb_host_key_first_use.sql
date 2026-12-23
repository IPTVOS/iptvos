-- Load balancers installed over SSH (owner's decision of 19 Dec 2026: the
-- SSH fingerprint is optional, IP and password are enough). Without a
-- fingerprint the panel takes the host key the server shows on first use and
-- saves it as the server's record, as it saves a key checked against a
-- fingerprint. This column says which way the saved key came, so the server
-- page can offer to compare it with the provider's console. Keys saved so far
-- were all checked against a fingerprint (migration 0204 cleared the rest).
ALTER TABLE engine_servers ADD COLUMN IF NOT EXISTS ssh_key_first_use boolean NOT NULL DEFAULT false;
