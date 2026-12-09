<?php

/**
 * Seed of the projects area (task A-02).
 *
 * Team 10 holds four projects, one of them empty so the delete endpoint has a
 * success case. Team 20 holds one project that belongs to another team, for the
 * 404 of a token of team 10. Every value is fixed, so the recorded cases stay
 * byte for byte stable between runs.
 *
 * @var Application $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Application;

InstanceSettings::unguarded(static function (): void {
    InstanceSettings::updateOrCreate(['id' => 0], ['is_api_enabled' => true]);
});

Team::forceCreate([
    'id' => 10,
    'name' => 'Team Alpha',
    'personal_team' => false,
    'show_boarding' => false,
]);

Team::forceCreate([
    'id' => 20,
    'name' => 'Team Beta',
    'personal_team' => false,
    'show_boarding' => false,
]);

$owner = User::forceCreate([
    'id' => 10,
    'name' => 'Jane Cooper',
    'email' => 'jane@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]);

// Creating a user also creates their personal team and made them its owner.
// The fixture user must be an owner of team 10 too.
$owner->teams()->syncWithoutDetaching([10 => ['role' => 'owner', 'access' => null]]);

$alpha = Project::forceCreate([
    'id' => 10,
    'uuid' => 'a02-project',
    'team_id' => 10,
    'name' => 'Project Alpha',
    'description' => 'The first project.',
]);

$beta = Project::forceCreate([
    'id' => 11,
    'uuid' => 'a02-project-beta',
    'team_id' => 10,
    'name' => 'Beta Project',
    'description' => null,
]);

Project::forceCreate([
    'id' => 12,
    'uuid' => 'a02-empty-project',
    'team_id' => 10,
    'name' => 'Empty Project',
    'description' => 'Deleted by the delete case.',
]);

Project::forceCreate([
    'id' => 13,
    'uuid' => 'a02-update-project',
    'team_id' => 10,
    'name' => 'Update Project',
    'description' => 'Renamed by the update case.',
]);

Project::forceCreate([
    'id' => 20,
    'uuid' => 'a02-other-project',
    'team_id' => 20,
    'name' => 'Other Team Project',
    'description' => null,
]);

// Every project created above already got its "production" environment from
// the model event. Give the ones the cases name a fixed uuid.
$alpha->environments()->where('name', 'production')->first()->forceFill(['uuid' => 'a02-env-production'])->save();

Environment::forceCreate([
    'id' => 11,
    'name' => 'staging',
    'project_id' => 10,
    'uuid' => 'a02-env-staging',
]);

$beta->environments()->where('name', 'production')->first()->forceFill(['uuid' => 'a02-env-beta'])->save();

Environment::forceCreate([
    'id' => 12,
    'name' => 'preview',
    'project_id' => 11,
    'uuid' => 'a02-env-deletable',
]);

foreach (['teams', 'users', 'team_user', 'personal_access_tokens', 'projects', 'environments', 'project_settings', 'audit_events'] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'project' => 'a02-project',
        'other_project' => 'a02-other-project',
        'unknown' => 'a02-unknown-project',
        'empty_project' => 'a02-empty-project',
        'update_project' => 'a02-update-project',
        'environment' => 'a02-env-production',
        'staging' => 'a02-env-staging',
        'deletable_environment' => 'a02-env-deletable',
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a02-read-secret-0000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a02-write-secret-000000000000000000000'),
        'delete' => apiFixtureToken(3, 10, '10', ['delete'], 'a02-delete-secret-00000000000000000000'),
        'deploy' => apiFixtureToken(4, 10, '10', ['deploy'], 'a02-deploy-secret-00000000000000000000'),
    ],
];
