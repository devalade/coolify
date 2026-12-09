#!/bin/sh
# Records the CDN delay table that commands/j04b_schedule_test.go compares
# against. Needs PHP 8.4 and the PHP app's vendor directory; no database.
#
#   COOLIFY_PHP_AUTOLOAD=/path/to/vendor/autoload.php ./record_cdn_delay.sh
set -eu

cd "$(dirname "$0")"
root=$(cd ../../../../.. && pwd)

export COOLIFY_PHP_AUTOLOAD=${COOLIFY_PHP_AUTOLOAD:-$root/vendor/autoload.php}

php record_cdn_delay.php >cdn-delay.json
