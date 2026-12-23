-- A newsletter leaves out the customers it no longer reaches and goes to the
-- most engaged first (store/newsletters.go): both look up a customer's sends.
CREATE INDEX IF NOT EXISTS newsletter_sends_customer ON newsletter_sends (customer_id, opened_at);
