#!/usr/bin/env php
<?php

/**
 * Records the API cases of an area from the PHP application.
 *
 *   php tests/Fixtures/api/record.php <area>           # (re)record cases/<n>-<name>.json
 *   php tests/Fixtures/api/record.php <area> --check   # fail if a case changed; write nothing
 *
 * The area is seeded by seed.php, which recreates the area database from the
 * PHP schema and runs the area seed script with real PHP models. This process
 * then boots the same application against that database and sends every
 * request of requests.php through the HTTP kernel in-process, exactly as a
 * request reaches PHP from the proxy. The Go replayer in go/tests/api sends
 * the recorded requests to the Go router and diffs the responses.
 */

declare(strict_types=1);

require __DIR__.'/support.php';

ini_set('display_errors', 'stderr');

/**
 * Runs seed.php in its own process and returns its JSON output, because the
 * application can only be booted once per process and the Go replayer has to
 * seed through the same script.
 *
 * @return array<string, mixed>
 */
function apiFixtureRecordSeed(string $area, string $database): array
{
    $command = [PHP_BINARY, apiFixtureRoot().'/tests/Fixtures/api/seed.php', $area];
    $environment = array_merge(getenv(), ['API_FIXTURE_DATABASE' => $database]);

    $process = proc_open($command, [1 => ['pipe', 'w'], 2 => ['pipe', 'w']], $pipes);
    if (! is_resource($process)) {
        throw new RuntimeException('Cannot start the seed script.');
    }

    $stdout = stream_get_contents($pipes[1]);
    $stderr = stream_get_contents($pipes[2]);
    fclose($pipes[1]);
    fclose($pipes[2]);
    $status = proc_close($process);

    fwrite(STDOUT, $stderr);
    if ($status !== 0) {
        throw new RuntimeException("The seed script failed for {$area} (exit {$status}).");
    }

    $seed = json_decode($stdout, true);
    if (! is_array($seed)) {
        throw new RuntimeException("The seed script did not print JSON: {$stdout}");
    }

    return $seed;
}

try {
    $arguments = array_values(array_filter(array_slice($argv, 1), static fn (string $arg): bool => ! str_starts_with($arg, '--')));
    $area = apiFixtureArgument([$argv[0], $arguments[0] ?? '']);
    $check = in_array('--check', $argv, true);

    $directory = apiFixtureAreaDir($area);
    $database = apiFixtureDatabaseName($area);

    $seed = apiFixtureRecordSeed($area, $database);
    $app = apiFixtureBoot(apiFixtureEnvironment($database));

    $requests = apiFixtureRequests($directory, $seed);
    $written = [];
    $differences = 0;

    foreach ($requests as $index => $request) {
        $sequence = $index + 1;
        $request = apiFixtureResolve($request, $seed);
        $response = apiFixtureSend($app, $request);

        $name = (string) ($request['name'] ?? '');
        $file = apiFixtureCaseFile($area, $sequence, $name);
        $expected = apiFixtureCaseJson($area, $sequence, $request, $response);

        if ($check) {
            $current = is_file($file) ? file_get_contents($file) : null;
            if ($current === $expected) {
                fwrite(STDOUT, sprintf("[check] %s unchanged\n", basename($file)));
            } else {
                $differences++;
                fwrite(STDOUT, sprintf("[check] %s differs from PHP\n", basename($file)));
                if ($current === null) {
                    fwrite(STDOUT, "  the case file is missing\n");
                } else {
                    fwrite(STDOUT, apiFixtureExplainDifference($current, $expected));
                }
            }

            continue;
        }

        apiFixtureWriteCase($area, $sequence, $request, $response);
        $written[basename($file)] = true;
        fwrite(STDOUT, sprintf(
            "[record] %s %s %s -> %d\n",
            basename($file),
            $request['method'] ?? 'GET',
            $request['path'] ?? '/',
            $response['status'],
        ));
    }

    if ($check) {
        exit($differences === 0 ? 0 : 1);
    }

    foreach (glob($directory.'/cases/*.json') ?: [] as $stale) {
        if (! isset($written[basename($stale)])) {
            unlink($stale);
            fwrite(STDOUT, sprintf("[record] removed stale %s\n", basename($stale)));
        }
    }

    fwrite(STDOUT, sprintf("[record] %s: %d cases in %s\n", $area, count($requests), $directory.'/cases'));
} catch (Throwable $exception) {
    fwrite(STDERR, '[record] '.$exception->getMessage()."\n");
    exit(1);
}

/**
 * Prints the first lines that differ between two case files.
 */
function apiFixtureExplainDifference(string $current, string $expected): string
{
    $currentLines = explode("\n", $current);
    $expectedLines = explode("\n", $expected);
    $output = '';

    for ($line = 0; $line < max(count($currentLines), count($expectedLines)); $line++) {
        $before = $currentLines[$line] ?? '<missing>';
        $after = $expectedLines[$line] ?? '<missing>';
        if ($before === $after) {
            continue;
        }

        $output .= sprintf("  line %d\n    file: %s\n    php:  %s\n", $line + 1, $before, $after);
        if (substr_count($output, "\n  line ") >= 5) {
            $output .= "  ...\n";
            break;
        }
    }

    return $output;
}
