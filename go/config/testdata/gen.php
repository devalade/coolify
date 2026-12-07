<?php

/*
 * Regenerates config-show.json from the real Laravel application for coolify.env.
 *
 * The output mirrors the JSON shape of the Go config package, so
 * go/config/config_test.go can prove that the Go port reads the same .env
 * values as Laravel's config repository.
 *
 * Usage, from the repository root of the port worktree:
 *
 *   php go/config/testdata/gen.php
 *
 * The F-02 worktree has no Composer vendor directory, so the script loads the
 * vendor directory of the main checkout by default. Override it with
 * COOLIFY_PHP_VENDOR, and the application root with COOLIFY_PHP_ROOT.
 */

$root = getenv('COOLIFY_PHP_ROOT') ?: dirname(__DIR__, 3);
$vendor = getenv('COOLIFY_PHP_VENDOR') ?: '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';

if (! is_file($root.'/bootstrap/app.php')) {
    fwrite(STDERR, "No Laravel application at {$root}/bootstrap/app.php.\n");
    exit(1);
}

if (! is_file($vendor)) {
    fwrite(STDERR, "No Composer autoloader at {$vendor}. Set COOLIFY_PHP_VENDOR.\n");
    exit(1);
}

require $vendor;

// Load the fixture the same way Laravel loads .env: mutable adapters, variable
// expansion, process environment left alone.
$env = Dotenv\Dotenv::createMutable(__DIR__, 'coolify.env');
$env->load();

$app = require $root.'/bootstrap/app.php';
$kernel = $app->make(Illuminate\Contracts\Console\Kernel::class);
$kernel->bootstrap();

$config = $app['config'];

$get = fn (string $key) => $config->get($key);
$string = fn ($value) => (string) $value;
$int = fn ($value) => (int) $value;
$bool = fn ($value) => (bool) $value;
$float = fn ($value) => (float) $value;
$strings = fn ($value) => array_values(array_map('strval', $value ?? []));
$nullableBool = fn ($value) => $value === null ? null : (bool) $value;
$nullableInt = fn ($value) => $value === null ? null : (int) $value;

$pgsql = $get('database.connections.pgsql');
$pgsqlOptions = $pgsql['options'] ?? [];

$replica = function (array $connection) use ($int, $string) {
    return [
        'host' => array_values($connection['host']),
        'port' => $int($connection['port']),
        'username' => $string($connection['username']),
        'password' => $string($connection['password']),
    ];
};

$redisConnection = fn (string $name) => [
    'url' => $string($get("database.redis.{$name}.url")),
    'host' => $string($get("database.redis.{$name}.host")),
    'username' => $string($get("database.redis.{$name}.username")),
    'password' => $string($get("database.redis.{$name}.password")),
    'port' => $int($get("database.redis.{$name}.port")),
    'database' => $int($get("database.redis.{$name}.database")),
];

$imageScan = [];
foreach ($get('constants.image_scan.images') as $name => $image) {
    $imageScan[$name] = [
        'repo' => $string($image['repo']),
        'version' => $string($image['version']),
        'digest' => $string($image['digest']),
    ];
}

$out = [
    'app' => [
        'id' => $string($get('app.id')),
        'port' => $int($get('app.port')),
        'name' => $string($get('app.name')),
        'env' => $string($get('app.env')),
        'debug' => $bool($get('app.debug')),
        'server_timing' => $bool($get('app.server_timing')),
        'url' => $string($get('app.url')),
        'asset_url' => $string($get('app.asset_url')),
        'timezone' => $string($get('app.timezone')),
        'locale' => $string($get('app.locale')),
        'fallback_locale' => $string($get('app.fallback_locale')),
        'faker_locale' => $string($get('app.faker_locale')),
        'key' => $string($get('app.key')),
        'cipher' => $string($get('app.cipher')),
        'maintenance' => [
            'driver' => $string($get('app.maintenance.driver')),
            'store' => $string($get('app.maintenance.store')),
        ],
    ],
    'api' => [
        'rate_limit' => $int($get('api.rate_limit')),
        'failed_request_rate_limit' => $int($get('api.failed_request_rate_limit')),
    ],
    'cache' => [
        'default' => $string($get('cache.default')),
        'prefix' => $string($get('cache.prefix')),
    ],
    'constants' => [
        'coolify' => [
            'version' => $string($get('constants.coolify.version')),
            'helper_version' => $string($get('constants.coolify.helper_version')),
            'self_hosted' => $bool($get('constants.coolify.self_hosted')),
            'autoupdate' => $bool($get('constants.coolify.autoupdate')),
            'base_config_path' => $string($get('constants.coolify.base_config_path')),
            'dev_data_volume' => $string($get('constants.coolify.dev_data_volume')),
            'dev_backups_volume' => $string($get('constants.coolify.dev_backups_volume')),
            'dev_seed_ip' => $string($get('constants.coolify.dev_seed_ip')),
            'registry_url' => $string($get('constants.coolify.registry_url')),
            'helper_image' => $string($get('constants.coolify.helper_image')),
            'rclone_image' => $string($get('constants.coolify.rclone_image')),
            'cdn_url' => $string($get('constants.coolify.cdn_url')),
            'versions_url' => $string($get('constants.coolify.versions_url')),
            'upgrade_script_url' => $string($get('constants.coolify.upgrade_script_url')),
            'releases_url' => $string($get('constants.coolify.releases_url')),
            'scheduled_jobs_dispatch_mode' => $string($get('constants.coolify.scheduled_jobs_dispatch_mode')),
        ],
        'cloud' => [
            'data_retention_days' => $int($get('constants.cloud.data_retention_days')),
        ],
        'urls' => [
            'docs' => $string($get('constants.urls.docs')),
            'contact' => $string($get('constants.urls.contact')),
        ],
        'services' => [
            'official' => $string($get('constants.services.official')),
            'file_name' => $string($get('constants.services.file_name')),
            'cache_key' => $string($get('constants.services.cache_key')),
        ],
        'terminal' => [
            'protocol' => $string($get('constants.terminal.protocol')),
            'host' => $string($get('constants.terminal.host')),
            'port' => $string($get('constants.terminal.port')),
            'command_timeout' => $int($get('constants.terminal.command_timeout')),
            'detach_keys' => $string($get('constants.terminal.detach_keys')),
            'console_history_lines' => $int($get('constants.terminal.console_history_lines')),
        ],
        'pusher' => [
            'host' => $string($get('constants.pusher.host')),
            'port' => $string($get('constants.pusher.port')),
            'app_key' => $string($get('constants.pusher.app_key')),
        ],
        'migration' => [
            'is_migration_enabled' => $bool($get('constants.migration.is_migration_enabled')),
        ],
        'seeder' => [
            'is_seeder_enabled' => $bool($get('constants.seeder.is_seeder_enabled')),
            'is_root_user_predefined' => $bool($get('constants.seeder.is_root_user_predefined')),
        ],
        'horizon' => [
            'is_horizon_enabled' => $bool($get('constants.horizon.is_horizon_enabled')),
            'is_scheduler_enabled' => $bool($get('constants.horizon.is_scheduler_enabled')),
        ],
        'docker' => [
            'minimum_required_version' => $string($get('constants.docker.minimum_required_version')),
            'stop_timeout_flag_since' => $string($get('constants.docker.stop_timeout_flag_since')),
        ],
        'image_scan' => [
            'images' => $imageScan,
        ],
        'ssh' => [
            'mux_enabled' => $bool($get('constants.ssh.mux_enabled')),
            'mux_persist_time' => $int($get('constants.ssh.mux_persist_time')),
            'mux_health_check_enabled' => $bool($get('constants.ssh.mux_health_check_enabled')),
            'mux_health_check_timeout' => $int($get('constants.ssh.mux_health_check_timeout')),
            'mux_lock_ttl' => $int($get('constants.ssh.mux_lock_ttl')),
            'mux_lock_timeout' => $int($get('constants.ssh.mux_lock_timeout')),
            'mux_orphan_min_age' => $int($get('constants.ssh.mux_orphan_min_age')),
            'mux_orphan_reap_enabled' => $bool($get('constants.ssh.mux_orphan_reap_enabled')),
            'connection_timeout' => $int($get('constants.ssh.connection_timeout')),
            'server_interval' => $int($get('constants.ssh.server_interval')),
            'command_timeout' => $int($get('constants.ssh.command_timeout')),
            'max_retries' => $int($get('constants.ssh.max_retries')),
            'handshake_max_retries' => $int($get('constants.ssh.handshake_max_retries')),
            'retry_base_delay' => $int($get('constants.ssh.retry_base_delay')),
            'retry_max_delay' => $int($get('constants.ssh.retry_max_delay')),
            'retry_multiplier' => $int($get('constants.ssh.retry_multiplier')),
            'host_key_checking' => $string($get('constants.ssh.host_key_checking')),
        ],
        'invitation' => [
            'link' => [
                'expiration_days' => $int($get('constants.invitation.link.expiration_days')),
            ],
        ],
        'email_change' => [
            'verification_code_expiry_minutes' => $int($get('constants.email_change.verification_code_expiry_minutes')),
        ],
        'sentinel' => [
            'dev_url' => $string($get('constants.sentinel.dev_url')),
            'push_force_interval_seconds' => $int($get('constants.sentinel.push_force_interval_seconds')),
        ],
        'github_runner' => [
            'image' => $string($get('constants.github_runner.image')),
            'dind_image' => $string($get('constants.github_runner.dind_image')),
            'sysbox' => [
                'version' => $string($get('constants.github_runner.sysbox.version')),
                'checksums' => [
                    'amd64' => $string($get('constants.github_runner.sysbox.checksums.amd64')),
                    'arm64' => $string($get('constants.github_runner.sysbox.checksums.arm64')),
                ],
            ],
        ],
        'webhooks' => [
            'feedback_discord_webhook' => $string($get('constants.webhooks.feedback_discord_webhook')),
            'dev_webhook' => $string($get('constants.webhooks.dev_webhook')),
        ],
        'server_checks' => [
            'notification_delay_min' => $int($get('constants.server_checks.notification_delay_min')),
            'notification_delay_max' => $int($get('constants.server_checks.notification_delay_max')),
            'notification_delay_scaling' => $float($get('constants.server_checks.notification_delay_scaling')),
        ],
    ],
    'database' => [
        'default' => $string($get('database.default')),
        'migrations' => $string($get('database.migrations')),
        'pgsql' => [
            'driver' => $string($pgsql['driver']),
            'url' => $string($pgsql['url']),
            'host' => $string($pgsql['host']),
            'port' => $int($pgsql['port']),
            'database' => $string($pgsql['database']),
            'username' => $string($pgsql['username']),
            'password' => $string($pgsql['password']),
            'charset' => $string($pgsql['charset']),
            'prefix' => $string($pgsql['prefix']),
            'prefix_indexes' => $bool($pgsql['prefix_indexes']),
            'search_path' => $string($pgsql['search_path']),
            'timezone' => $string($pgsql['timezone']),
            'sslmode' => $string($pgsql['sslmode']),
            'disable_prepares' => $bool(reset($pgsqlOptions)),
            'read' => isset($pgsql['read']) ? $replica($pgsql['read']) : null,
            'write' => isset($pgsql['write']) ? $replica($pgsql['write']) : null,
            'sticky' => $bool($pgsql['sticky'] ?? false),
        ],
        'redis' => [
            'client' => $string($get('database.redis.client')),
            'cluster' => $string($get('database.redis.options.cluster')),
            'prefix' => $string($get('database.redis.options.prefix')),
            'default' => $redisConnection('default'),
            'cache' => $redisConnection('cache'),
        ],
    ],
    'hashing' => [
        'driver' => $string($get('hashing.driver')),
        'bcrypt' => [
            'rounds' => $int($get('hashing.bcrypt.rounds')),
        ],
        'argon' => [
            'memory' => $int($get('hashing.argon.memory')),
            'threads' => $int($get('hashing.argon.threads')),
            'time' => $int($get('hashing.argon.time')),
        ],
    ],
    'mail' => [
        'default' => $string($get('mail.default')),
        'mailers' => [
            'smtp' => [
                'transport' => $string($get('mail.mailers.smtp.transport')),
                'host' => $string($get('mail.mailers.smtp.host')),
                'port' => $int($get('mail.mailers.smtp.port')),
                'encryption' => $string($get('mail.mailers.smtp.encryption')),
                'username' => $string($get('mail.mailers.smtp.username')),
                'password' => $string($get('mail.mailers.smtp.password')),
                'local_domain' => $string($get('mail.mailers.smtp.local_domain')),
            ],
            'resend' => [
                'transport' => $string($get('mail.mailers.resend.transport')),
            ],
            'ses' => [
                'transport' => $string($get('mail.mailers.ses.transport')),
            ],
            'mailgun' => [
                'transport' => $string($get('mail.mailers.mailgun.transport')),
            ],
            'postmark' => [
                'transport' => $string($get('mail.mailers.postmark.transport')),
            ],
            'sendmail' => [
                'transport' => $string($get('mail.mailers.sendmail.transport')),
                'path' => $string($get('mail.mailers.sendmail.path')),
            ],
            'log' => [
                'transport' => $string($get('mail.mailers.log.transport')),
                'channel' => $string($get('mail.mailers.log.channel')),
            ],
            'array' => [
                'transport' => $string($get('mail.mailers.array.transport')),
            ],
            'failover' => [
                'transport' => $string($get('mail.mailers.failover.transport')),
                'mailers' => $strings($get('mail.mailers.failover.mailers')),
            ],
        ],
        'from' => [
            'address' => $string($get('mail.from.address')),
            'name' => $string($get('mail.from.name')),
        ],
        'markdown' => [
            'theme' => $string($get('mail.markdown.theme')),
        ],
    ],
    'queue' => [
        'default' => $string($get('queue.default')),
        'redis' => [
            'connection' => $string($get('queue.connections.redis.connection')),
            'queue' => $string($get('queue.connections.redis.queue')),
            'retry_after' => $int($get('queue.connections.redis.retry_after')),
            'block_for' => $nullableInt($get('queue.connections.redis.block_for')),
            'after_commit' => $bool($get('queue.connections.redis.after_commit')),
        ],
        'database' => [
            'table' => $string($get('queue.connections.database.table')),
            'queue' => $string($get('queue.connections.database.queue')),
            'retry_after' => $int($get('queue.connections.database.retry_after')),
            'after_commit' => $bool($get('queue.connections.database.after_commit')),
        ],
        'failed' => [
            'driver' => $string($get('queue.failed.driver')),
            'database' => $string($get('queue.failed.database')),
            'table' => $string($get('queue.failed.table')),
        ],
    ],
    'session' => [
        'driver' => $string($get('session.driver')),
        'lifetime' => $int($get('session.lifetime')),
        'expire_on_close' => $bool($get('session.expire_on_close')),
        'encrypt' => $bool($get('session.encrypt')),
        'connection' => $string($get('session.connection')),
        'table' => $string($get('session.table')),
        'store' => $string($get('session.store')),
        'cookie' => $string($get('session.cookie')),
        'xsrf_cookie' => $string($get('session.xsrf_cookie')),
        'path' => $string($get('session.path')),
        'domain' => $string($get('session.domain')),
        'secure' => $nullableBool($get('session.secure')),
        'http_only' => $bool($get('session.http_only')),
        'same_site' => $string($get('session.same_site')),
    ],
    'subscription' => [
        'provider' => $string($get('subscription.provider')),
        'stripe_api_key' => $string($get('subscription.stripe_api_key')),
        'stripe_webhook_secret' => $string($get('subscription.stripe_webhook_secret')),
        'stripe_excluded_plans' => $string($get('subscription.stripe_excluded_plans')),
        'stripe_price_id_dynamic_monthly' => $string($get('subscription.stripe_price_id_dynamic_monthly')),
        'stripe_price_id_dynamic_yearly' => $string($get('subscription.stripe_price_id_dynamic_yearly')),
    ],
];

$json = json_encode($out, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n";
file_put_contents(__DIR__.'/config-show.json', $json);

fwrite(STDOUT, "Wrote ".__DIR__.'/config-show.json'." (".strlen($json)." bytes)\n");
