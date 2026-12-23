-- Optional access rules per line (empty = no restriction):
-- allowed_ips: IPs or CIDR networks, allowed_countries: ISO 3166 codes,
-- allowed_uas: user agent substrings (case-insensitive).
ALTER TABLE users
    ADD COLUMN allowed_ips TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN allowed_countries TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN allowed_uas TEXT[] NOT NULL DEFAULT '{}';
