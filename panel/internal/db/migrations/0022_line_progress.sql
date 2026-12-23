-- Watch progress of movies and episodes per line, so "continue watching"
-- follows the customer from one device to the next.
CREATE TABLE line_progress (
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    key     TEXT   NOT NULL, -- movie:<id> | episode:<id> | series:<id>
    pos     REAL   NOT NULL,
    dur     REAL   NOT NULL DEFAULT 0,
    at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, key)
);
