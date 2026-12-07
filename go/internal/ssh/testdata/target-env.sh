#!/usr/bin/env bash
# Starts the SSH target of e2e/ssh-target.sh and prints the environment that
# TestP01AgainstSSHTarget reads. The test runs on the host, so the container's
# address is printed instead of its name.
#
#   eval "$(go/internal/ssh/testdata/target-env.sh)"
#   (cd go && go test ./internal/ssh -run TestP01AgainstSSHTarget -v)
set -euo pipefail

network="${1:-bridge}"
root="$(cd "$(dirname "$0")/../../../.." && pwd)"

"$root/e2e/ssh-target.sh" start "$network" >/dev/null

name="${SSH_TARGET_CONTAINER:-coolify-e2e-ssh-target}"
host="$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$name")"
if [[ -z "$host" ]]; then
    echo "the SSH target $name has no address" >&2
    exit 1
fi

echo "export SSH_TARGET_HOST=$host"
echo "export SSH_TARGET_PORT=22"
echo "export SSH_TARGET_USER=root"
echo "export SSH_TARGET_KEY_FILE=$root/e2e/.auth/ssh-target-key"
