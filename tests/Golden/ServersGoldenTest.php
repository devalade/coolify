<?php

/**
 * Golden test: what Coolify sends to a server when a user validates it, and
 * when the user validates and installs the missing prerequisites or Docker.
 *
 * Each fixture in tests/Fixtures/golden/servers/ (and each of its variants)
 * runs the real action through the recording transports. The ordered calls,
 * the written files and the error the user sees are compared with
 * tests/Fixtures/golden/servers/expected/<case>.yaml. Format: the docblock of
 * GoldenHarness.
 *
 * Accept an intended change: UPDATE_GOLDEN_SNAPSHOTS=1 php artisan test
 * --compact tests/Golden/ServersGoldenTest.php, then review the diff of
 * tests/Fixtures/golden/servers/.
 */

use App\Models\Server;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Tests\Golden\Support\GoldenHarness;
use Tests\TestCase;

uses(TestCase::class, RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();

    // In a worktree the vendor directory is a symlink to another checkout, so
    // its autoloader loads that checkout's harness, which does not know the
    // server operations. Run the suite where the checkout has its own vendor.
    $harness = (new ReflectionClass(GoldenHarness::class))->getFileName();
    if (realpath($harness) !== realpath(__DIR__.'/Support/GoldenHarness.php')) {
        $this->markTestSkipped('The golden harness of another checkout is loaded (vendor is a symlink).');
    }
});

it('sends the recorded commands to the server', function (string $path, ?string $variant) {
    $fixture = GoldenHarness::load($path, $variant);
    $case = pathinfo($path, PATHINFO_FILENAME).($variant === null ? '' : "-{$variant}");

    GoldenHarness::assertMatchesExpected(GoldenHarness::run($fixture), 'servers', $case, $fixture['compare'] ?? 'exact');
})->with(function () {
    $cases = GoldenHarness::cases('servers');
    if ($cases !== []) {
        return $cases;
    }

    // A worktree can see the fixtures but not its own harness. The beforeEach
    // skips this case; it fails when a checkout with its own vendor has no
    // server fixtures.
    return ['fixture-not-visible' => [__DIR__.'/../Fixtures/golden/servers/validate.yaml', null]];
});
