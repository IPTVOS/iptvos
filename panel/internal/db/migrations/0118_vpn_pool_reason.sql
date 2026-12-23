-- Pool servers follow the vendor (vpn.Service.syncPool, every ten minutes):
-- when the vendor no longer lists a server – the pool subscription ended or
-- the assignment was removed – or switched it off, the panel disables the
-- server and remembers why, so it can switch it on again by itself when the
-- vendor lists it again. Empty: the admin decides about the switch.
ALTER TABLE vpn_servers ADD COLUMN IF NOT EXISTS pool_reason TEXT NOT NULL DEFAULT ''; -- '' | expired | removed | pool_off
