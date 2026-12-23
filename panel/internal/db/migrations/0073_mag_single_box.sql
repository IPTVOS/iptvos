-- A MAG line is one set-top box: one MAC address (checked by the API) and
-- always one connection, however the line is changed (edit, mass edit,
-- renewal with a package).
UPDATE users SET max_connections = 1 WHERE kind = 'mag' AND max_connections <> 1;

CREATE FUNCTION mag_one_connection() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.kind = 'mag' THEN
        NEW.max_connections := 1;
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER users_mag_one_connection BEFORE INSERT OR UPDATE OF max_connections, kind ON users
    FOR EACH ROW EXECUTE FUNCTION mag_one_connection();
