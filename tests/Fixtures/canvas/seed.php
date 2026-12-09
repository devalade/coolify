#!/usr/bin/env php
<?php

/**
 * Seeds the A-20 canvas database and prints what the requests refer to.
 *
 *   php tests/Fixtures/canvas/seed.php
 *
 * The recorder and the Go replay both run this script, so the PHP models write
 * the same rows with the same ids and session rows in both runs.
 */

declare(strict_types=1);

require __DIR__.'/../api/support.php';

ini_set('display_errors', 'stderr');

try {
    $database = getenv('A20_DATABASE') ?: 'coolify_a20';

    fwrite(STDERR, "[seed] {$database}\n");

    apiFixtureResetDatabase($database);
    apiFixtureLoadSchema($database);
    $environment = apiFixtureEnvironment($database);
    $environment['SESSION_DRIVER'] = 'database';
    $app = apiFixtureBoot($environment);
    $seed = apiFixtureSeedScript(__DIR__.'/a20', $app, $database);

    $json = json_encode($seed, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
    if ($json === false) {
        throw new RuntimeException('Cannot encode the seed output: '.json_last_error_msg());
    }

    fwrite(STDOUT, $json."\n");
    exit(0);
} catch (Throwable $exception) {
    fwrite(STDERR, '[seed] '.$exception->getMessage()."\n");
    exit(1);
}
