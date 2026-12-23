-- One Servers page (#65, K-223): the panel's own server is the "main" row
-- (its agent enrolls by itself, it takes no viewers yet); every other server
-- is a load balancer ("lb"), installed over SSH or with the one-line command.
-- The SSH address and the host key pinned on the first connect are kept for
-- "Update agent"; the root password never is.
ALTER TABLE engine_servers
    ADD COLUMN role         TEXT NOT NULL DEFAULT 'lb' CHECK (role IN ('main', 'lb')),
    ADD COLUMN ssh_host     TEXT NOT NULL DEFAULT '',
    ADD COLUMN ssh_port     INT  NOT NULL DEFAULT 22,
    ADD COLUMN ssh_host_key TEXT NOT NULL DEFAULT '';  -- authorized_keys line, pinned on the first connect

CREATE UNIQUE INDEX engine_servers_one_main ON engine_servers (role) WHERE role = 'main';
CREATE UNIQUE INDEX engine_servers_ssh_host ON engine_servers (lower(ssh_host)) WHERE ssh_host <> '';
