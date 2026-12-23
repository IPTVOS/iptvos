#!/bin/sh
# Sets the root password from TESTVM_ROOT_PASSWORD (the panel's setup logs in
# with it once, then switches to its own key) and hands over to systemd.
set -e
if [ -z "${TESTVM_ROOT_PASSWORD:-}" ]; then
  echo "testvm: set TESTVM_ROOT_PASSWORD in .env (dev only)" >&2
  exit 1
fi
echo "root:${TESTVM_ROOT_PASSWORD}" | chpasswd
unset TESTVM_ROOT_PASSWORD
exec /sbin/init
