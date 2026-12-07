<?php

/**
 * Writes testdata/handwritten/expected.yaml from the same case.json that
 * TestHandWrittenTranscriptMatchesThePhpFormat reads.
 *
 * The expected transcript is the PHP app's own output (GoldenDecoder, GoldenNormalizer and
 * Symfony's YAML dumper), so the Go harness cannot agree with itself by accident. Run it from
 * this directory after editing case.json:
 *
 *     php generate.php
 *
 * It needs a checkout's vendor directory; this worktree may not have one, so it falls back to the
 * main checkout. Only the pure decoder and normalizer are loaded from this worktree.
 */

$root = dirname(__DIR__, 4);
$autoload = $root.'/vendor/autoload.php';
if (! is_file($autoload)) {
    $autoload = '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';
}

require $autoload;
require $root.'/tests/Golden/Support/GoldenDecoder.php';
require $root.'/tests/Golden/Support/GoldenNormalizer.php';

use Symfony\Component\Yaml\Yaml;
use Tests\Golden\Support\GoldenDecoder;
use Tests\Golden\Support\GoldenNormalizer;

$case = json_decode(file_get_contents(__DIR__.'/handwritten/case.json'), true, flags: JSON_THROW_ON_ERROR);

$transcript = GoldenDecoder::decode($case['processes'], $case['host_names']);
$transcript = GoldenNormalizer::normalize($transcript, $case['generated_ids']);

$http = array_map(fn (array $request) => array_filter($request, fn ($value) => $value !== ''), $case['http'] ?? []);

$document = [
    'operation' => $case['operation'],
    'calls' => $transcript['calls'],
    'files' => $transcript['files'],
    'http' => $http,
    'error' => $case['error'] ?? null,
];

$flags = Yaml::DUMP_MULTI_LINE_LITERAL_BLOCK | Yaml::DUMP_EMPTY_ARRAY_AS_SEQUENCE | Yaml::DUMP_COMPACT_NESTED_MAPPING;
file_put_contents(__DIR__.'/handwritten/expected.yaml', Yaml::dump($document, 12, 2, $flags));

echo "wrote handwritten/expected.yaml\n";
