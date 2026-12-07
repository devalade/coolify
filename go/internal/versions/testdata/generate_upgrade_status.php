<?php

// Generates upgrade_status.json and the compare-and-write command fixture from
// the real App\Services\CoolifyUpgradeStatus, so the Go port is checked against
// the PHP implementation rather than against a hand-written expectation.
//
// Usage: php generate_upgrade_status.php > upgrade_status.json

require '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';

use App\Services\CoolifyUpgradeStatus;

$now = new DateTimeImmutable('2026-12-07T12:00:00+00:00');

$cases = [
    ['name' => 'empty', 'content' => '', 'running' => '4.5.0', 'target' => '4.6.0'],
    ['name' => 'whitespace', 'content' => "  \n", 'running' => '4.5.0', 'target' => '4.6.0'],
    ['name' => 'step one', 'content' => '1|Downloading configuration files|2026-12-07T11:59:00+00:00', 'running' => '4.5.0', 'target' => '4.6.0'],
    ['name' => 'step five recent', 'content' => '5|Starting new containers|2026-12-07T11:59:30+00:00', 'running' => '4.5.0', 'target' => '4.6.0'],
    ['name' => 'stale', 'content' => '3|Pulling Docker images|2026-12-07T11:40:00+00:00', 'running' => '4.5.0', 'target' => '4.6.0'],
    ['name' => 'future timestamp', 'content' => '2|Updating environment|2026-12-07T12:05:00+00:00', 'running' => '4.5.0', 'target' => '4.6.0'],
    ['name' => 'step six target reached', 'content' => '6|Upgrade complete|2026-12-07T11:59:00+00:00', 'running' => '4.6.0', 'target' => '4.6.0'],
    ['name' => 'step six target newer', 'content' => '6|Upgrade complete|2026-12-07T11:59:00+00:00', 'running' => '4.7.0', 'target' => '4.6.0'],
    ['name' => 'step six waiting', 'content' => '6|Upgrade complete|2026-12-07T11:59:00+00:00', 'running' => '4.5.0', 'target' => '4.6.0'],
    ['name' => 'step six non-numeric target', 'content' => '6|Upgrade complete|2026-12-07T11:59:00+00:00', 'running' => '4.5.0', 'target' => 'latest'],
    ['name' => 'error', 'content' => 'error|Pull failed|2026-12-07T11:59:00+00:00', 'running' => '4.5.0', 'target' => '4.6.0'],
    ['name' => 'malformed status', 'content' => 'nonsense', 'running' => '4.5.0', 'target' => '4.6.0'],
    ['name' => 'invalid timestamp', 'content' => '1|x|not-a-date', 'running' => '4.5.0', 'target' => '4.6.0'],
    ['name' => 'non-numeric step', 'content' => 'abc|Starting|2026-12-07T11:59:00+00:00', 'running' => '4.5.0', 'target' => '4.6.0'],
    ['name' => 'prefixed step', 'content' => '3abc|Pulling|2026-12-07T11:59:00+00:00', 'running' => '4.5.0', 'target' => '4.6.0'],
    ['name' => 'extra separators', 'content' => '2|Updating|extra|2026-12-07T11:59:00+00:00', 'running' => '4.5.0', 'target' => '4.6.0'],
    ['name' => 'padded content', 'content' => '  4|Stopping containers|2026-12-07T11:59:00+00:00  ', 'running' => '4.5.0', 'target' => '4.6.0'],
    ['name' => 'empty message', 'content' => '2||2026-12-07T11:59:00+00:00', 'running' => '4.5.0', 'target' => '4.6.0'],
];

$statuses = [];
foreach ($cases as $case) {
    $statuses[] = [
        'name' => $case['name'],
        'content' => $case['content'],
        'running_version' => $case['running'],
        'target_version' => $case['target'],
        'now' => $now->format(DateTimeInterface::RFC3339),
        'stale_minutes' => 10,
        'expected' => CoolifyUpgradeStatus::fromFile($case['content'], $case['running'], $case['target'], $now, 10),
    ];
}

$running = [
    ['content' => '1|Downloading|2026-12-07T11:59:00+00:00', 'now' => '2026-12-07T12:00:00+00:00'],
    ['content' => '5|Starting|2026-12-07T11:45:01+00:00', 'now' => '2026-12-07T12:00:00+00:00'],
    ['content' => '2|x|2026-12-07T11:44:00+00:00', 'now' => '2026-12-07T12:00:00+00:00'],
    ['content' => '6|x|2026-12-07T11:59:00+00:00', 'now' => '2026-12-07T12:00:00+00:00'],
    ['content' => 'error|x|2026-12-07T11:59:00+00:00', 'now' => '2026-12-07T12:00:00+00:00'],
    ['content' => '01|x|2026-12-07T11:59:00+00:00', 'now' => '2026-12-07T12:00:00+00:00'],
    ['content' => '3|x|nope', 'now' => '2026-12-07T12:00:00+00:00'],
    ['content' => '3|x', 'now' => '2026-12-07T12:00:00+00:00'],
];

$runningCases = [];
foreach ($running as $case) {
    $runningCases[] = [
        'content' => $case['content'],
        'now' => $case['now'],
        'expected' => CoolifyUpgradeStatus::isRunning($case['content'], new DateTimeImmutable($case['now'])),
    ];
}

$commands = [];
foreach ([
    ['', "error|Failed|2026-12-07T12:00:00+00:00"],
    ['1|Downloading|2026-12-07T11:59:00+00:00', "error|Pull failed|2026-12-07T12:00:00+00:00"],
    ["2|It's updating|2026-12-07T11:59:00+00:00", "error|It's broken|2026-12-07T12:00:00+00:00"],
] as [$expected, $line]) {
    $commands[] = [
        'expected' => $expected,
        'line' => $line,
        'command' => CoolifyUpgradeStatus::compareAndWriteCommand($expected, $line),
    ];
}

echo json_encode([
    'status' => $statuses,
    'running' => $runningCases,
    'commands' => $commands,
], JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES), "\n";
