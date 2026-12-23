# DEV ONLY: a fresh Ubuntu 24.04 "VM" for testing the panel's server setup
# over SSH (load balancers, the self-hosted installer). Runs systemd as
# PID 1 with SSH and root password login – like a new rented server – and
# its own Docker storage, so the setup installs everything inside it
# exactly as on a real machine. Started with
# `docker compose --profile vms up -d` (see docker-compose.yml); another
# Ubuntu with --build-arg UBUNTU=26.04.
ARG UBUNTU=24.04
FROM ubuntu:${UBUNTU}
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update -qq \
 && apt-get install -y -qq --no-install-recommends systemd systemd-sysv dbus openssh-server sudo ca-certificates curl iproute2 kmod iptables openssl procps less nano >/dev/null \
 && sed -i 's/^#\?PermitRootLogin.*/PermitRootLogin yes/; s/^#\?PasswordAuthentication.*/PasswordAuthentication yes/' /etc/ssh/sshd_config \
 && rm -f /etc/ssh/ssh_host_* \
 && systemctl enable ssh \
 # container leftovers a real server does not have
 && systemctl mask systemd-firstboot.service systemd-udevd.service systemd-modules-load.service getty.target console-getty.service 2>/dev/null; \
 rm -rf /var/lib/apt/lists/*
# Host keys per container (a cloned image would share them otherwise).
RUN printf '[Unit]\nDescription=SSH host keys\nBefore=ssh.service\nConditionPathExists=!/etc/ssh/ssh_host_ed25519_key\n[Service]\nType=oneshot\nExecStart=/usr/bin/ssh-keygen -A\n[Install]\nWantedBy=multi-user.target\n' > /etc/systemd/system/sshkeys.service \
 && systemctl enable sshkeys
COPY entrypoint.sh /usr/local/sbin/testvm-entrypoint
RUN chmod 755 /usr/local/sbin/testvm-entrypoint
STOPSIGNAL SIGRTMIN+3
ENTRYPOINT ["/usr/local/sbin/testvm-entrypoint"]
