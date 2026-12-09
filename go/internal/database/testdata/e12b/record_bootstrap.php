<?php

/*
 * Recording bootstrap for the E-12b golden fixture.
 *
 * In a worktree `vendor` is a symlink to the main checkout, so the Composer
 * autoloader maps the Tests\ namespace to the main checkout's tests directory.
 * The worktree's GoldenHarness would then never load. Loading the worktree
 * files by path first keeps the run against this checkout's harness, which is
 * what records the fixture.
 *
 * Run from the worktree root:
 *
 *   UPDATE_GOLDEN_SNAPSHOTS=1 ./vendor/bin/pest \
 *     --bootstrap go/internal/database/testdata/e12b/record_bootstrap.php \
 *     tests/Golden/DatabasesGoldenTest.php --filter e12-s3
 */

require __DIR__.'/../../../../../vendor/autoload.php';

require_once __DIR__.'/../../../../../tests/Golden/Support/GoldenDecoder.php';
require_once __DIR__.'/../../../../../tests/Golden/Support/GoldenNormalizer.php';
require_once __DIR__.'/../../../../../tests/Golden/Support/GoldenComparator.php';
require_once __DIR__.'/../../../../../tests/Golden/Support/GoldenHarness.php';
