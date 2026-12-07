<?php

// Generates version_compare.json with PHP's own version_compare, so the Go port
// is checked against the same rules PHP runs in production.
// Usage: php generate_version_compare.php > ../testdata/version_compare.json

$corpus = [
    '', '0', '1', '1.0', '1.0.0', '1.0.0.0', '1.0.1', '1.10', '1.9', '2', '4.0.0',
    '4.6', '4.6.0', '4.6.0-beta', '4.6.0-beta.1', '4.6.0-beta.2', '4.6.0-rc.1',
    '4.6.0-RC1', '4.6.0rc1', '4.6.0-alpha', '4.6.0-a', '4.6.0-dev', '4.6.0-pl1',
    '4.6.0-p1', '4.6.0+build5', 'v1.2.3', '1.0.0.foo', '1.0.0.bar', '1.0.0.zzz',
    '1.0.0.aaa', '1.0.0#', '#1.0', '1.0.0-0', '1.0.0_1', '1.0.0+1', '10.0.0',
    '9.9.9', '3.8.0', '3.8', '3.7.20', '1.1.5', '1.0.19', '0001.02.0003',
];

$pairs = [];
foreach ($corpus as $a) {
    foreach ($corpus as $b) {
        $pairs[] = ['a' => $a, 'b' => $b, 'compare' => version_compare($a, $b)];
    }
}

echo json_encode($pairs, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES), "\n";
