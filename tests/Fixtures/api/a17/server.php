<?php

/**
 * Fixture git provider of the git sources area (task A-17).
 *
 * record.php records the GitHub endpoints in-process, so the App installation
 * token and repository calls need a provider that answers the same on every
 * run. seed.php starts this file with PHP's built-in server on
 * 127.0.0.1:18017; the Go replay seeds through the same script and reaches the
 * same server.
 *
 * Run it by hand with:
 *
 *   php -S 127.0.0.1:18017 tests/Fixtures/api/a17/server.php
 */

declare(strict_types=1);

$path = (string) parse_url((string) ($_SERVER['REQUEST_URI'] ?? '/'), PHP_URL_PATH);
$method = (string) ($_SERVER['REQUEST_METHOD'] ?? 'GET');

header('Content-Type: application/json');

if ($path === '/__health') {
    echo json_encode(['ok' => true]);

    return;
}

if ($method === 'POST' && preg_match('#^/app/installations/[0-9]+/access_tokens$#', $path) === 1) {
    echo json_encode([
        'token' => 'ghs_a17_fixture_installation_token',
        'expires_at' => '2099-01-01T00:00:00Z',
    ]);

    return;
}

if ($method === 'GET' && $path === '/installation/repositories') {
    $page = (int) ($_GET['page'] ?? 1);
    if ($page > 1) {
        echo json_encode(['total_count' => 2, 'repositories' => []]);

        return;
    }

    echo json_encode([
        'total_count' => 2,
        'repositories' => [
            ['id' => 2, 'name' => 'zeta', 'full_name' => 'Jane/zeta', 'private' => true],
            ['id' => 1, 'name' => 'alpha', 'full_name' => 'Jane/alpha', 'private' => true],
        ],
    ]);

    return;
}

if ($method === 'GET' && preg_match('#^/repos/([^/]+)/([^/]+)/branches$#', $path, $matches) === 1) {
    if ($matches[2] === 'missing') {
        http_response_code(404);
        echo json_encode(['message' => 'Not Found']);

        return;
    }

    echo json_encode([
        ['name' => 'main', 'commit' => ['sha' => 'a17main']],
        ['name' => 'develop', 'commit' => ['sha' => 'a17develop']],
    ]);

    return;
}

http_response_code(404);
echo json_encode(['message' => 'Not Found']);
