<?php

/*
 * Sends one job with the real App\Support\GoJobBridge, which proves that the
 * PHP signature is the one the Go receiver accepts.
 *
 * Usage: php dispatch.php <url> <app key> <envelope id>
 */

use App\Support\GoJobBridge;

require dirname(__DIR__, 4).'/app/Support/GoJobBridge.php';

if ($argc !== 4) {
    fwrite(STDERR, "usage: dispatch.php <url> <app key> <envelope id>\n");
    exit(2);
}

try {
    $bridge = new GoJobBridge($argv[2], $argv[1]);

    echo $bridge->dispatch('go-ping', ['resource' => 'app-1'], $argv[3]), "\n";
} catch (Throwable $exception) {
    fwrite(STDERR, $exception->getMessage()."\n");
    exit(1);
}
