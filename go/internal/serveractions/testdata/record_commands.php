<?php

/**
 * Prints the command fixtures of the package and security update actions.
 *
 * The actions are static command builders; the golden harness starts at a job
 * or action entry point, so this script records their output instead. The Go
 * test compares its builders with testdata/commands.json, which this script
 * wrote from the PHP code.
 *
 *   COOLIFY_PHP_AUTOLOAD=/path/to/coolify/vendor/autoload.php \
 *   php go/internal/serveractions/testdata/record_commands.php > \
 *     go/internal/serveractions/testdata/commands.json
 */

$autoload = getenv('COOLIFY_PHP_AUTOLOAD') ?: '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';
require $autoload;

use App\Actions\Server\ConfigureAutomaticSecurityUpdates;
use App\Actions\Server\RemoveUnusedPackages;
use App\Actions\Server\UpdatePackage;

$commands = [];
foreach (['apt', 'dnf', 'zypper', 'pacman', 'apk'] as $manager) {
    $commands['update_all'][$manager] = UpdatePackage::commands($manager);
    $commands['update_package'][$manager] = UpdatePackage::commands($manager, "'foo' 'bar'");
    $commands['remove_unused'][$manager] = RemoveUnusedPackages::commands($manager);
}

foreach (['apt', 'dnf'] as $manager) {
    foreach ([true, false] as $enabled) {
        $commands['security_updates'][$manager][$enabled ? 'enable' : 'disable'] = ConfigureAutomaticSecurityUpdates::commands($manager, $enabled, '03:30');
    }
    $commands['configured_check'][$manager] = ConfigureAutomaticSecurityUpdates::configuredCheckCommand($manager, '03:30');
    $commands['support'][$manager] = ConfigureAutomaticSecurityUpdates::supportFor($manager);
}

$commands['apt_config'] = ConfigureAutomaticSecurityUpdates::aptConfig();
$commands['timer_drop_in'] = ConfigureAutomaticSecurityUpdates::timerDropIn('03:30');
$commands['service_drop_in'] = ConfigureAutomaticSecurityUpdates::serviceDropIn();
$commands['timer_pattern_valid'] = (bool) preg_match(ConfigureAutomaticSecurityUpdates::TIME_PATTERN, '03:30');
$commands['timer_pattern_invalid'] = (bool) preg_match(ConfigureAutomaticSecurityUpdates::TIME_PATTERN, '3:30');

echo json_encode($commands, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES), "\n";
