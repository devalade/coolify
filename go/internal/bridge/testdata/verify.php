<?php

/*
 * Verifies a request that the Go client signed, which proves that both sides
 * build the same canonical string. The body is read from stdin.
 *
 * Usage: php verify.php <app key> <unix timestamp> <signature> [now]
 * Prints "valid" or "invalid" and exits 0.
 */

use App\Support\GoJobBridge;

require dirname(__DIR__, 4).'/app/Support/GoJobBridge.php';

if ($argc < 4) {
    fwrite(STDERR, "usage: verify.php <app key> <unix timestamp> <signature> [now]\n");
    exit(2);
}

$body = stream_get_contents(STDIN);
$now = isset($argv[4]) ? (int) $argv[4] : null;

try {
    $bridge = new GoJobBridge($argv[1]);

    echo $bridge->verify((int) $argv[2], is_string($body) ? $body : '', $argv[3], GoJobBridge::MAX_SKEW, $now) ? "valid\n" : "invalid\n";
} catch (Throwable $exception) {
    fwrite(STDERR, $exception->getMessage()."\n");
    exit(1);
}
