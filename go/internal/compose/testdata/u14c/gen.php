<?php
// Generates the PHP goldens of U-14c from the real label helpers:
//   php gen.php scenarios.json expected.json
// The password hashes are random, so every hash is replaced by a placeholder.
require '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';
$app = require '/Users/macuser/Works/opensource/coollabsio/coolify/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

$scenarios = json_decode(file_get_contents($argv[1]), true);
$expected = [];
foreach ($scenarios as $scenario) {
    $auth = $scenario['basic_auth'] ?? null;
    $enabled = $auth !== null;
    $username = $auth['username'] ?? null;
    $password = $auth['password'] ?? null;
    $noindex = collect($scenario['noindex'] ?? []);
    $domains = collect($scenario['domains']);
    if ($scenario['proxy'] === 'traefik') {
        $labels = fqdnLabelsForTraefik(
            uuid: $scenario['uuid'],
            domains: $domains,
            is_force_https_enabled: $scenario['force_https'],
            onlyPort: $scenario['only_port'],
            is_gzip_enabled: $scenario['gzip'],
            is_stripprefix_enabled: $scenario['stripprefix'],
            redirect_direction: $scenario['redirect'],
            is_http_basic_auth_enabled: $enabled,
            http_basic_auth_username: $username,
            http_basic_auth_password: $password,
            http_basic_auth_bcrypt_cost: $auth['bcrypt_cost'] ?? null,
            noindex_domains: $noindex,
            certificate_resolver: $scenario['resolver'],
        );
    } else {
        $labels = fqdnLabelsForCaddy(
            network: $scenario['network'],
            uuid: $scenario['uuid'],
            domains: $domains,
            is_force_https_enabled: $scenario['force_https'],
            onlyPort: $scenario['only_port'],
            is_gzip_enabled: $scenario['gzip'],
            is_stripprefix_enabled: $scenario['stripprefix'],
            redirect_direction: $scenario['redirect'],
            is_http_basic_auth_enabled: $enabled,
            http_basic_auth_username: $username,
            http_basic_auth_password: $password,
            noindex_domains: $noindex,
            is_traffic_analytics_enabled: $scenario['traffic_analytics'],
            supports_log_append: $scenario['supports_log_append'],
            supports_basic_auth_directive: $scenario['supports_basic_auth_directive'],
            http_basic_auth_bcrypt_cost: $auth['bcrypt_cost'] ?? null,
            http_basic_auth_argon2id_options: isset($auth['argon2id']) ? ['memory_cost' => $auth['argon2id']['memory_cost'], 'time_cost' => $auth['argon2id']['time_cost']] : [],
            is_permanent_redirect_enabled: $scenario['permanent_redirect'] ?? false,
        );
    }
    $lines = $labels->map(fn ($label) => preg_replace('/\$(2y\$\d+\$[.\/A-Za-z0-9]{53}|argon2id\$[^"\s]+)/', '<HASH>', $label))->sort()->values()->all();
    $expected[$scenario['name']] = $lines;
}
file_put_contents($argv[2], json_encode($expected, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)."\n");
