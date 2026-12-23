-- Adult content per line: allow = everything visible, pin = the web player
-- locks adult categories behind a PIN, hide = adult channels never leave
-- the server (playlist, player_api, EPG, playback).
ALTER TABLE users
    ADD COLUMN adult_mode TEXT NOT NULL DEFAULT 'allow'
        CHECK (adult_mode IN ('allow', 'pin', 'hide')),
    ADD COLUMN adult_pin_hash TEXT NOT NULL DEFAULT '';
