-- #192: a line's playback address. "auto" sends each player to the stream
-- server's HTTPS address where it is known to handle TLS (browsers, our
-- apps, a client that came over HTTPS) and to its HTTP address otherwise
-- (MAG and other old set-top boxes, unknown players); "https" and "http"
-- force one (HTTPS only where the server has a certificate for the address).
ALTER TABLE users ADD COLUMN play_scheme TEXT NOT NULL DEFAULT 'auto' CHECK (play_scheme IN ('auto', 'https', 'http'));
