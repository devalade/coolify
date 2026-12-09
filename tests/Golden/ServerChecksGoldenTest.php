<?php

/**
 * Golden test: what Coolify sends to a server during its periodic checks.
 *
 * Each fixture in tests/Fixtures/golden/server-checks/ (and each of its
 * variants) runs the real job through the recording transports. The ordered
 * calls are compared with tests/Fixtures/golden/server-checks/expected/<case>.yaml.
 * Format: the docblock of GoldenHarness.
 *
 * Accept an intended change: UPDATE_GOLDEN_SNAPSHOTS=1 php artisan test
 * --compact tests/Golden/ServerChecksGoldenTest.php, then review the diff of
 * tests/Fixtures/golden/server-checks/.
 */

use App\Models\Server;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Tests\Golden\Support\GoldenHarness;
use Tests\TestCase;

uses(TestCase::class, RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();

    // In a worktree the vendor directory is a symlink to another checkout, so
    // its autoloader loads that checkout's harness. Run the suite where the
    // checkout has its own vendor.
    $harness = (new ReflectionClass(GoldenHarness::class))->getFileName();
    if (realpath($harness) !== realpath(__DIR__.'/Support/GoldenHarness.php')) {
        $this->markTestSkipped('The golden harness of another checkout is loaded (vendor is a symlink).');
    }
});

it('sends the recorded check commands to the server', function (string $path, ?string $variant) {
    $fixture = GoldenHarness::load($path, $variant);
    $case = pathinfo($path, PATHINFO_FILENAME).($variant === null ? '' : "-{$variant}");

    GoldenHarness::assertMatchesExpected(GoldenHarness::run($fixture), 'server-checks', $case, $fixture['compare'] ?? 'exact');
})->with(function () {
    $cases = GoldenHarness::cases('server-checks');
    if ($cases !== []) {
        return $cases;
    }

    return ['fixture-not-visible' => [__DIR__.'/../Fixtures/golden/server-checks/connection.yaml', null]];
});
