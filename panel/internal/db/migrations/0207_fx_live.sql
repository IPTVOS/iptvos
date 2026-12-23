-- Live exchange rates (#177): a currency of the shop can take its rate from
-- a public source once a day instead of the rate typed by hand. Off for
-- every currency until the operator switches it on.
-- fx_live: {"max_move_pct": 5, "currencies": {"TRY": {"live": true,
-- "markup_pct": 2, "rate": 36.5, "date": "2026-12-18", "source":
-- "frankfurter", "held": {...}}}, "checked_at": "...", "error": ""}.
-- billing_config.fx keeps the rate in use (a live one with its markup).
ALTER TABLE billing_config ADD COLUMN fx_live JSONB NOT NULL DEFAULT '{}';
