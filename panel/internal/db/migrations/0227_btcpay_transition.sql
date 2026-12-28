-- Local host control only. Saving operator or reseller settings must never
-- implicitly reopen checkout or discard the credentials of pending orders.
ALTER TABLE billing_config ADD COLUMN btcpay_paused BOOLEAN NOT NULL DEFAULT false;

-- No polling window here: a stale pending order still needs investigation.
CREATE VIEW btcpay_transition AS
SELECT c.btcpay_paused AS paused,
       count(o.id) FILTER (WHERE o.status='pending') AS pending,
       count(o.id) FILTER (WHERE o.status='pending' AND o.by_seller) AS pending_reseller,
       count(o.id) FILTER (WHERE o.status='pending' AND o.invoice_id='') AS missing_invoice,
       count(o.id) FILTER (WHERE o.status='pending' AND o.created_at < now()-interval '72 hours') AS outside_poll_window,
       count(o.id) FILTER (WHERE o.status='failed') AS failed,
       count(o.id) FILTER (WHERE o.status='expired') AS expired,
       count(o.id) FILTER (WHERE o.status='invalid') AS invalid
FROM billing_config c LEFT JOIN orders o ON o.method='btcpay' AND o.status <> 'paid'
WHERE c.id=1 GROUP BY c.btcpay_paused;
