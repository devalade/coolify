<?php

/*
 * Deterministic replacements for the random suffixes of the ACME file actions, so the recorded
 * transcripts are stable. The functions live in the namespace of the actions, where PHP resolves an
 * unqualified call before the global one.
 */

namespace App\Actions\Proxy {

    function random_bytes(int $length): string
    {
        return str_repeat("\0", $length);
    }

    function tempnam(string $directory, string $prefix): string|false
    {
        $path = $directory.'/'.$prefix.'deterministic';
        file_put_contents($path, '');

        return $path;
    }
}
