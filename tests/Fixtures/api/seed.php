#!/usr/bin/env php
<?php

/**
 * Seeds an API fixture area and prints the values its requests refer to.
 *
 *   php tests/Fixtures/api/seed.php <area>
 *
 * The recorder and the Go replayer both call this script, so the PHP models
 * write the same rows with the same ids and secrets in both runs. The database
 * is recreated from tests/Fixtures/schema/pgsql-schema.sql first.
 *
 * stdout is the JSON seed output and nothing else. Diagnostics go to stderr.
 */

declare(strict_types=1);

require __DIR__.'/support.php';

ini_set('display_errors', 'stderr');

try {
    $area = apiFixtureArgument($argv);
    $directory = apiFixtureAreaDir($area);
    $database = apiFixtureDatabaseName($area);

    fwrite(STDERR, "[seed] {$area} -> {$database}\n");

    apiFixtureResetDatabase($database);
    apiFixtureLoadSchema($database);
    $app = apiFixtureBoot(apiFixtureEnvironment($database));
    $seed = apiFixtureSeedScript($directory, $app, $database);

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
