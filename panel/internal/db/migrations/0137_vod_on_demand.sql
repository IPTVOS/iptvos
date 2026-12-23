-- VOD titles run on demand (IPT-322): one added by hand took the form's
-- default and ran around the clock, holding a provider connection.
UPDATE streams SET on_demand = true WHERE stream_type = 'vod' AND NOT on_demand;
