-- Adult Content: what a followed studio takes by itself.
CREATE TABLE IF NOT EXISTS adult_studio_rules (
    wanted_id      BIGINT PRIMARY KEY REFERENCES wanted (id) ON DELETE CASCADE,
    include_words  TEXT[] NOT NULL DEFAULT '{}', -- a title must hold one of them
    exclude_words  TEXT[] NOT NULL DEFAULT '{}', -- and none of these
    since          DATE,                         -- scenes from this date; NULL = when it was followed, less the settings' days
    max_per_search INT NOT NULL DEFAULT 0        -- 0 = the settings' number
);
