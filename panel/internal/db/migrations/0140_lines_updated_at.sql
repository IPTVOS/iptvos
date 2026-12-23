-- Reseller API v1: lines changed since … (IPT-404).

-- users.updated_at (0001) is the last change of what a billing system
-- compares (GET /api/v1/lines?updated_since=…, the module's
-- reconciliation). Some writes set it, others not: the trigger sets it
-- whenever such a field changes. A connection count, the last use or the
-- network learning do not move it; a line's set-top boxes do.
CREATE INDEX users_updated_at ON users (updated_at, id);

CREATE FUNCTION users_touch() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.updated_at := now();
    RETURN NEW;
END $$;

CREATE TRIGGER users_touch BEFORE UPDATE ON users FOR EACH ROW
    WHEN ((OLD.username, OLD.password, OLD.status, OLD.exp_date, OLD.max_connections, OLD.is_trial, OLD.owner_id,
           OLD.package_id, OLD.notes, OLD.kind, OLD.customer_id, OLD.restream_package_id, OLD.extra_connections, OLD.external_ref)
          IS DISTINCT FROM
          (NEW.username, NEW.password, NEW.status, NEW.exp_date, NEW.max_connections, NEW.is_trial, NEW.owner_id,
           NEW.package_id, NEW.notes, NEW.kind, NEW.customer_id, NEW.restream_package_id, NEW.extra_connections, NEW.external_ref))
    EXECUTE FUNCTION users_touch();

CREATE FUNCTION stb_devices_touch_line() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE users SET updated_at = now() WHERE id = COALESCE(NEW.user_id, OLD.user_id);
    IF TG_OP = 'UPDATE' AND NEW.user_id <> OLD.user_id THEN
        UPDATE users SET updated_at = now() WHERE id = OLD.user_id;
    END IF;
    RETURN NULL;
END $$;

CREATE TRIGGER stb_devices_touch_line AFTER INSERT OR DELETE OR UPDATE OF mac, user_id ON stb_devices
    FOR EACH ROW EXECUTE FUNCTION stb_devices_touch_line();
