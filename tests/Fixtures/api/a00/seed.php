<?php

/**
 * Seed of the version area (task A-00).
 *
 * The instance root team and root user (id 0) own one token with the read
 * ability and one without it. Fixed ids and fixed secrets keep the recorded
 * cases byte for byte stable between runs.
 *
 * @var Application $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Application;

InstanceSettings::unguarded(static function (): void {
    InstanceSettings::updateOrCreate(['id' => 0], ['is_api_enabled' => true]);
});

Team::forceCreate([
    'id' => 0,
    'name' => 'Root Team',
    'personal_team' => false,
    'show_boarding' => false,
]);

User::forceCreate([
    'id' => 0,
    'name' => 'Root',
    'email' => 'root@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 0,
]);

apiFixtureSyncSequence('teams');
apiFixtureSyncSequence('users');
apiFixtureSyncSequence('team_user');

return [
    'database' => $database,
    'ids' => [
        'team' => 0,
        'user' => 0,
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 0, '0', ['read'], 'a00-read-secret-000000000000000000000000'),
        'deploy' => apiFixtureToken(2, 0, '0', ['deploy'], 'a00-deploy-secret-00000000000000000000'),
    ],
];
