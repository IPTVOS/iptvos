-- newsletter_sends.state 'sending': the e-mail to this recipient is under way.
-- What is left of it when the panel stops becomes 'unclear'.
CREATE INDEX IF NOT EXISTS newsletter_sends_sending ON newsletter_sends (newsletter_id) WHERE state = 'sending';
