-- The mode of the live channels a provider's automatic additions create
-- (store/runmode.go): live, on_demand or stopped.
ALTER TABLE providers ADD COLUMN auto_add_mode TEXT NOT NULL DEFAULT 'on_demand'
    CHECK (auto_add_mode IN ('live', 'on_demand', 'stopped'));
