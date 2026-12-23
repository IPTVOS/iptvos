-- Brand colour of the shop (order box of the checkout); empty = the default dark blue.
ALTER TABLE billing_config ADD COLUMN shop_color TEXT NOT NULL DEFAULT '' CHECK (shop_color = '' OR shop_color ~ '^#[0-9a-fA-F]{6}$');
