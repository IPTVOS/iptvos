-- Load balancers installed over SSH: until now the panel saved the first SSH
-- host key a server showed, without anything to compare it with. Such a key
-- proves nothing, so it is not kept as the server's identity: the next
-- "Update agent" asks once for the key's SHA256 fingerprint from the
-- provider's console and saves the key that matches it (install.go). From
-- here on a key is saved only after that comparison and is never replaced.
UPDATE engine_servers SET ssh_host_key = '' WHERE role = 'lb' AND ssh_host_key <> '';
