#!/bin/sh
# Records the five PHP schedule scenarios that commands/j01_schedule_test.go
# compares against. Needs PHP 8.4, the PHP app's vendor directory, and a
# Postgres with tests/Fixtures/schema/pgsql-schema.sql loaded.
#
#   COOLIFY_PHP_AUTOLOAD=/path/to/vendor/autoload.php \
#   DB_HOST=127.0.0.1 DB_PORT=55432 DB_DATABASE=coolify_j01 \
#   DB_USERNAME=postgres DB_PASSWORD=pg ./record_scenarios.sh
set -eu

cd "$(dirname "$0")"
root=$(cd ../../../.. && pwd)

export DB_CONNECTION=${DB_CONNECTION:-pgsql}
export DB_HOST=${DB_HOST:-127.0.0.1}
export DB_PORT=${DB_PORT:-55432}
export DB_DATABASE=${DB_DATABASE:-coolify_j01}
export DB_USERNAME=${DB_USERNAME:-postgres}
export DB_PASSWORD=${DB_PASSWORD:-pg}
export COOLIFY_PHP_AUTOLOAD=${COOLIFY_PHP_AUTOLOAD:-$root/vendor/autoload.php}

record() {
	file=$1
	shift
	env "$@" php record_schedule.php >"$file"
}

record self-hosted-production.json \
	APP_ENV=production SELF_HOSTED=true IS_AUTO_UPDATE_ENABLED=false
record self-hosted-auto-update.json \
	APP_ENV=production SELF_HOSTED=true IS_AUTO_UPDATE_ENABLED=true \
	AUTO_UPDATE_FREQUENCY='0 3 * * *' UPDATE_CHECK_FREQUENCY='*/30 * * * *' \
	INSTANCE_TIMEZONE=Europe/Paris
record cloud-production.json \
	APP_ENV=production SELF_HOSTED=false IS_AUTO_UPDATE_ENABLED=false
record cloud-sequential.json \
	APP_ENV=production SELF_HOSTED=false SCHEDULED_JOBS_DISPATCH_MODE=sequential \
	IS_AUTO_UPDATE_ENABLED=false
record local-dev.json \
	APP_ENV=local SELF_HOSTED=true IS_AUTO_UPDATE_ENABLED=false
