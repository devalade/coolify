<?php

/*
 * Recording bootstrap for the E-16 golden fixtures.
 *
 * In a worktree `vendor` is a symlink to the main checkout, so the Composer
 * autoloader maps the Tests\ namespace to the main checkout's tests directory.
 * The worktree's GoldenHarness would then never load, and the harness skips
 * itself on purpose. Loading the worktree files by path first keeps the test
 * running against this checkout's code, which is what records the fixture.
 */

require __DIR__.'/../../../../../vendor/autoload.php';

require_once __DIR__.'/../../../../../tests/Golden/Support/GoldenDecoder.php';
require_once __DIR__.'/../../../../../tests/Golden/Support/GoldenNormalizer.php';
require_once __DIR__.'/../../../../../tests/Golden/Support/GoldenComparator.php';
require_once __DIR__.'/../../../../../tests/Golden/Support/GoldenHarness.php';
