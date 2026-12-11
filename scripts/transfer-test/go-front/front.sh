#!/usr/bin/env bash
# front.sh <main|transfer-target> <compose args...>: Go in front of the PHP app of that dev instance (run from anywhere).
# Needs the images: docker build -t coolify-go:dev -f go/docker/development/Dockerfile go, then
# docker build -t coolify-go-ssh:e20f scripts/transfer-test/go-front. E20F_GO_PREFIXES= (empty) sends everything to PHP.
set -euo pipefail
name=$1; shift
cd "$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
envf="$(dirname "$(git rev-parse --path-format=absolute --git-common-dir)")/.dev-instances/$name.env"
files=(-f docker-compose.dev-multi.yml)
if [[ $name == main ]]; then
  export E20F_PHP_PORT=28000 E20F_SSH_MOUNT=$PWD/storage/app/ssh
else
  files+=(-f docker-compose.dev-side-by-side.yml)
  export E20F_PHP_PORT=28020 E20F_SSH_MOUNT=ssh_data
fi
# The Go image has no release.json; PHP takes the version from it when COOLIFY_VERSION is empty.
export COOLIFY_VERSION=${COOLIFY_VERSION:-$(jq -r .stable.coolify release.json)}
export E20F_GO_PREFIXES=${E20F_GO_PREFIXES-/api/v1/servers}
# The Go image has no upstream.json: without it the Sentinel check asks for version 0.0.0.
export E20F_UPSTREAM=$PWD/upstream.json
exec docker compose -p coolify-dev-$name "${files[@]}" -f scripts/transfer-test/go-front/front.yml --env-file .env --env-file $envf --profile mailpit --profile minio "$@"
