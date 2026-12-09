#!/usr/bin/env php
<?php

/**
 * Records the A-20 canvas cases from the PHP application.
 *
 *   DATABASE_URL=postgres://postgres:pg@127.0.0.1:55432/coolify \
 *     php tests/Fixtures/canvas/record.php
 *
 * The canvas API is session-authenticated (the browser calls it with its
 * session and the X-Canvas-Team header), which the shared API recorder cannot
 * express: it sends every request from a clean auth state. This recorder runs
 * the same seed, the same in-process HTTP kernel, and the same case format,
 * with the session rows the seed writes, so go/tests/api replays the case files
 * with SESSION_DRIVER=database.
 */

declare(strict_types=1);

require __DIR__.'/../api/support.php';

ini_set('display_errors', 'stderr');

use App\Models\Team;
use App\Models\User;
use Illuminate\Contracts\Http\Kernel as HttpKernel;
use Illuminate\Http\Request;

const A20_AREA = 'a20';

/**
 * Writes one case file in the A-00 format, named <sequence>-<name>.json.
 *
 * @param  array<string, mixed>  $case
 * @param  array<string, mixed>  $response
 */
function a20WriteCase(string $directory, int $sequence, array $case, array $response): void
{
    $name = (string) ($case['name'] ?? '');
    if (preg_match('/^[a-z0-9][a-z0-9-]*$/', $name) !== 1) {
        throw new RuntimeException("Invalid case name '{$name}'.");
    }

    $payload = [
        'area' => A20_AREA,
        'sequence' => $sequence,
        'name' => $name,
        'request' => [
            'method' => (string) ($case['method'] ?? 'GET'),
            'path' => (string) ($case['path'] ?? '/'),
            'query' => (string) ($case['query'] ?? ''),
            'headers' => (object) ($case['headers'] ?? []),
            'body' => $case['body'] ?? null,
        ],
        'response' => $response,
    ];

    $json = json_encode($payload, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
    if ($json === false) {
        throw new RuntimeException("Cannot encode {$name}: ".json_last_error_msg());
    }

    file_put_contents(sprintf('%s/cases/%02d-%s.json', $directory, $sequence, $name), $json."\n");
}

try {
    $directory = __DIR__.'/'.A20_AREA;
    $database = getenv('A20_DATABASE') ?: 'coolify_a20';

    fwrite(STDERR, "[record] {$database}\n");

    apiFixtureResetDatabase($database);
    apiFixtureLoadSchema($database);
    // The canvas API authenticates with the browser session, so the whole
    // process reads the sessions table the seed wrote, not the array driver.
    $environment = apiFixtureEnvironment($database);
    $environment['SESSION_DRIVER'] = 'database';
    $app = apiFixtureBoot($environment);

    $seed = apiFixtureSeedScript($directory, $app, $database);
    $requests = apiFixtureRequests($directory, $seed);

    // actingAs() and withSession() of the PHP test suite: the guard holds the
    // user before the request, and the session holds the active team. The
    // request also carries the seeded session cookie, which the Go replay uses
    // to authenticate through the same sessions table.
    $users = [
        'admin' => User::query()->findOrFail((int) $seed['ids']['admin']),
        'member' => User::query()->findOrFail((int) $seed['ids']['member']),
    ];
    $teams = [
        'admin' => Team::query()->findOrFail((int) $seed['ids']['team']),
        'member' => Team::query()->findOrFail((int) $seed['ids']['team']),
    ];

    if (! is_dir($directory.'/cases') && ! mkdir($directory.'/cases', 0777, true) && ! is_dir($directory.'/cases')) {
        throw new RuntimeException('Cannot create the cases directory.');
    }

    $written = [];
    foreach ($requests as $index => $case) {
        $sequence = $index + 1;
        $case = apiFixtureResolve($case, $seed);

        // The session store is a singleton, so a case would keep the previous
        // case's attributes; Laravel starts one store per request.
        $app['auth']->forgetGuards();
        $app['session']->driver()->flush();
        $app->instance('session.store', $app['session']->driver());

        $user = $case['user'] ?? null;
        if (is_string($user) && isset($users[$user])) {
            $app['session']->driver()->put('currentTeam', $teams[$user]);
            $app['auth']->guard('web')->setUser($users[$user]);
        }

        $server = [];
        foreach ((array) ($case['headers'] ?? []) as $name => $value) {
            $key = strtoupper(str_replace('-', '_', (string) $name));
            $server['HTTP_'.$key] = (string) $value;
            if (in_array($key, ['CONTENT_TYPE', 'CONTENT_LENGTH'], true)) {
                $server[$key] = (string) $value;
            }
        }

        $path = (string) $case['path'];
        if (($case['query'] ?? '') !== '') {
            $path .= '?'.ltrim((string) $case['query'], '?');
        }

        // Request::create does not read the Cookie header into $request->cookies,
        // so the session cookie must be passed as the cookie array.
        $cookies = [];
        foreach (explode(';', (string) ($case['headers']['Cookie'] ?? '')) as $pair) {
            [$name, $value] = array_pad(explode('=', trim($pair), 2), 2, '');
            if ($name !== '') {
                $cookies[$name] = $value;
            }
        }

        $request = Request::create(
            $path,
            strtoupper((string) ($case['method'] ?? 'GET')),
            [],
            $cookies,
            [],
            $server,
            isset($case['body']) && $case['body'] !== null ? (string) $case['body'] : '',
        );
        $app->instance('request', $request);

        $kernel = $app->make(HttpKernel::class);
        $response = $kernel->handle($request);
        $kernel->terminate($request, $response);

        $content = (string) $response->getContent();
        $contentType = strtolower((string) $response->headers->get('Content-Type', ''));
        if (str_contains($contentType, 'json')) {
            $body = json_decode($content, false, 512, JSON_THROW_ON_ERROR);
            $recorded = ['status' => $response->getStatusCode(), 'body' => $body, 'body_format' => 'json'];
        } else {
            $recorded = ['status' => $response->getStatusCode(), 'body' => $content, 'body_format' => 'text'];
        }

        a20WriteCase($directory, $sequence, $case, $recorded);
        $written[basename(sprintf('%02d-%s.json', $sequence, $case['name']))] = true;
        fwrite(STDOUT, sprintf("[record] %02d-%s %s %s -> %d\n", $sequence, $case['name'], $case['method'], $case['path'], $recorded['status']));
    }

    foreach (glob($directory.'/cases/*.json') ?: [] as $stale) {
        if (! isset($written[basename($stale)])) {
            unlink($stale);
            fwrite(STDOUT, sprintf("[record] removed stale %s\n", basename($stale)));
        }
    }

    fwrite(STDOUT, sprintf("[record] %d cases\n", count($requests)));
} catch (Throwable $exception) {
    fwrite(STDERR, '[record] '.$exception->getMessage()."\n");
    exit(1);
}
