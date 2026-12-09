<?php

/**
 * Seeds the A-20 canvas database with fixed ids.
 *
 * The recorder (tests/Fixtures/canvas/record.php) and the Go replay
 * (go/tests/api/a20_canvas_test.go) both run this script through the same PHP
 * models, so both stacks read the same rows. The canvas API authenticates with
 * the browser session, not a bearer token: this script therefore writes two
 * sessions rows in the PHP format, one for the admin and one for the member,
 * and returns the cookie value that names each of them.
 */

declare(strict_types=1);

use App\Models\Application;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\ResourceLink;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\DB;

const A20_TEAM = 10;
const A20_OTHER_TEAM = 20;
const A20_ADMIN = 10;
const A20_MEMBER = 11;
const A20_OUTSIDER = 12;
const A20_SERVER = 100;
const A20_EXTRA_SERVER = 101;
const A20_PROJECT = 30;
const A20_BLOG = 31;
const A20_FOREIGN_PROJECT = 32;
const A20_STAGING = 40;
const A20_PRODUCTION = 41;
const A20_BARE_PROJECT = 33;
const A20_STOREFRONT = 200;
const A20_ORDERS = 201;
const A20_SERVICE = 210;
const A20_DATABASE = 220;
const A20_TAG_FRONTEND = 300;
const A20_TAG_BACKEND = 301;
const A20_CSRF_TOKEN = 'a20csrftokenxxxxxxxxxxxxxxxxxxxxxxxxxxxx';
const A20_SESSION_ADMIN = 'a20adminsessionxxxxxxxxxxxxxxxxxxxxxxxxx';
const A20_SESSION_MEMBER = 'a20membersessionxxxxxxxxxxxxxxxxxxxxxxxx';

/**
 * Writes a PHP session row that signs in $userId, in the format both stacks
 * read: base64(PHP-encrypt(PHP-serialize(attributes))).
 */
function a20SeedSession(string $id, int $userId, int $teamId): void
{
    config(['session.driver' => 'database']);

    // A fresh store per session: the session manager caches its driver, and a
    // second setId on the cached store would keep the first session in memory.
    $manager = app('session');
    $manager->forgetDrivers();
    app()->forgetInstance('session.store');

    $session = $manager->driver();
    $session->setId($id);
    $session->start();
    $session->put('_token', A20_CSRF_TOKEN);
    $session->put(Auth::guard('web')->getName(), $userId);
    $session->put('currentTeam', $teamId);
    $session->save();
}

InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(
    ['id' => 0],
    ['is_api_enabled' => true],
));

Server::flushIdentityMap();

$team = Team::forceCreate([
    'id' => A20_TEAM,
    'name' => 'Canvas team',
    'personal_team' => false,
    'show_boarding' => false,
]);

$otherTeam = Team::forceCreate([
    'id' => A20_OTHER_TEAM,
    'name' => 'Other team',
    'personal_team' => false,
    'show_boarding' => false,
]);

$admin = User::forceCreate([
    'id' => A20_ADMIN,
    'name' => 'Jane Cooper',
    'email' => 'jane@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => A20_TEAM,
]);

$member = User::forceCreate([
    'id' => A20_MEMBER,
    'name' => 'Alex Morgan',
    'email' => 'alex@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => A20_TEAM,
]);

$outsider = User::forceCreate([
    'id' => A20_OUTSIDER,
    'name' => 'Sam Reed',
    'email' => 'sam@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => A20_OTHER_TEAM,
]);

$team->members()->attach($admin->id, ['role' => 'admin']);
$team->members()->attach($member->id, ['role' => 'member']);
$otherTeam->members()->attach($outsider->id, ['role' => 'owner']);

$server = Server::factory()->create([
    'id' => A20_SERVER,
    'uuid' => 'a20-server-main',
    'team_id' => A20_TEAM,
    'name' => 'main-server',
    'ip' => '203.0.113.10',
]);
$server->settings()->update([
    'is_reachable' => false,
    'is_usable' => false,
    'is_metrics_enabled' => false,
]);
$server->forceFill([
    'server_metadata' => ['os' => 'Debian GNU/Linux 12', 'arch' => 'amd64', 'cpus' => 4, 'memory_bytes' => 8589934592],
    'proxy' => ['type' => 'TRAEFIK', 'status' => 'running'],
])->saveQuietly();

$extraServer = Server::factory()->create([
    'id' => A20_EXTRA_SERVER,
    'uuid' => 'a20-server-extra',
    'team_id' => A20_TEAM,
    'name' => 'extra-server',
    'ip' => '203.0.113.11',
]);
$extraServer->settings()->update([
    'is_reachable' => false,
    'is_usable' => false,
    'is_metrics_enabled' => false,
]);

$destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
$extraDestination = StandaloneDocker::query()->where('server_id', $extraServer->id)->firstOrFail();

$project = Project::factory()->create([
    'id' => A20_PROJECT,
    'uuid' => 'a20-project-shop',
    'team_id' => A20_TEAM,
    'name' => 'Shop',
]);
$production = $project->environments()->where('name', 'production')->firstOrFail();
$production->forceFill(['id' => A20_PRODUCTION, 'uuid' => 'a20-env-production'])->saveQuietly();

$staging = Environment::factory()->create([
    'id' => A20_STAGING,
    'uuid' => 'a20-env-staging',
    'project_id' => A20_PROJECT,
    'name' => 'staging',
]);

$blog = Project::factory()->create([
    'id' => A20_BLOG,
    'uuid' => 'a20-project-blog',
    'team_id' => A20_TEAM,
    'name' => 'Blog',
]);
$blog->environments()->where('name', 'production')->firstOrFail()
    ->forceFill(['uuid' => 'a20-env-blog'])->saveQuietly();

$bare = Project::factory()->create([
    'id' => A20_BARE_PROJECT,
    'uuid' => 'a20-project-bare',
    'team_id' => A20_TEAM,
    'name' => 'Bare',
]);
$bare->environments()->delete();

$foreign = Project::factory()->create([
    'id' => A20_FOREIGN_PROJECT,
    'uuid' => 'a20-project-foreign',
    'team_id' => A20_OTHER_TEAM,
    'name' => 'Foreign',
]);
$foreign->environments()->where('name', 'production')->firstOrFail()
    ->forceFill(['uuid' => 'a20-env-foreign'])->saveQuietly();

$storefront = Application::factory()->create([
    'environment_id' => $production->id,
    'destination_id' => $destination->id,
    'destination_type' => $destination->getMorphClass(),
    'name' => 'storefront',
    'git_branch' => 'main',
    'build_pack' => 'nixpacks',
    'fqdn' => 'https://web.example.com, https://www.example.com,',
    'status' => 'running:healthy',
]);
$storefront->forceFill(['id' => A20_STOREFRONT, 'uuid' => 'a20-app-storefront'])->saveQuietly();
$storefront->additional_servers()->attach($extraServer->id, [
    'standalone_docker_id' => $extraDestination->id,
    'status' => 'running:healthy',
]);

$orders = Application::factory()->create([
    'environment_id' => $staging->id,
    'destination_id' => $destination->id,
    'destination_type' => $destination->getMorphClass(),
    'name' => 'orders-api',
    'build_pack' => 'dockerimage',
    'docker_registry_image_name' => 'ghcr.io/acme/orders',
    'docker_registry_image_tag' => 'v1.2.3',
    'fqdn' => null,
    'status' => 'exited',
]);
$orders->forceFill(['id' => A20_ORDERS, 'uuid' => 'a20-app-orders'])->saveQuietly();

$service = Service::factory()->create([
    'environment_id' => $production->id,
    'server_id' => $server->id,
    'destination_id' => $destination->id,
    'destination_type' => $destination->getMorphClass(),
    'name' => 'stack',
]);
$service->forceFill(['id' => A20_SERVICE, 'uuid' => 'a20-service-stack'])->saveQuietly();
ServiceApplication::forceCreate([
    'name' => 'ghost',
    'service_id' => $service->id,
    'fqdn' => 'https://ghost.example.com',
    'status' => 'running:healthy',
]);
ServiceDatabase::forceCreate([
    'name' => 'mysql',
    'service_id' => $service->id,
    'status' => 'running:healthy',
]);

$database = new StandalonePostgresql;
$database->forceFill([
    'id' => A20_DATABASE,
    'uuid' => 'a20-db-shop',
    'name' => 'shop-db',
    'image' => 'postgres:17-alpine',
    'postgres_password' => 'a20-secret-password',
    'postgres_user' => 'postgres',
    'status' => 'running:healthy',
    'environment_id' => $production->id,
    'destination_id' => $destination->id,
    'destination_type' => $destination->getMorphClass(),
])->saveQuietly();

$link = ResourceLink::create([
    'environment_id' => $production->id,
    'source_type' => $storefront->getMorphClass(),
    'source_id' => $storefront->id,
    'target_type' => $database->getMorphClass(),
    'target_id' => $database->id,
    'label' => 'DATABASE_URL',
    'created_by' => $admin->id,
]);
$link->forceFill(['uuid' => 'a20-link-storefront-db'])->saveQuietly();

$production->forceFill(['canvas_positions' => [
    'a20-app-storefront' => ['x' => 10, 'y' => -20],
    'a20-app-gone' => ['x' => 1, 'y' => 1],
]])->saveQuietly();

$frontend = Tag::forceCreate(['id' => A20_TAG_FRONTEND, 'uuid' => 'a20-tag-frontend', 'name' => 'frontend', 'team_id' => A20_TEAM]);
$backend = Tag::forceCreate(['id' => A20_TAG_BACKEND, 'uuid' => 'a20-tag-backend', 'name' => 'backend', 'team_id' => A20_TEAM]);
$storefront->tags()->attach($frontend->id);
$database->tags()->attach($backend->id);

SharedEnvironmentVariable::forceCreate([
    'id' => 400,
    'key' => 'API_KEY',
    'value' => 'a20-team-secret-value',
    'comment' => 'Team API key',
    'type' => 'team',
    'team_id' => A20_TEAM,
]);
SharedEnvironmentVariable::forceCreate([
    'id' => 401,
    'key' => 'DB_HOST',
    'value' => 'a20-project-secret-value',
    'type' => 'project',
    'team_id' => A20_TEAM,
    'project_id' => A20_PROJECT,
]);
SharedEnvironmentVariable::forceCreate([
    'id' => 402,
    'key' => 'SERVER_MODE',
    'value' => 'a20-server-secret-value',
    'type' => 'server',
    'team_id' => A20_TEAM,
    'server_id' => $server->id,
]);

EnvironmentVariable::forceCreate([
    'key' => 'API_KEY',
    'value' => '{{team.API_KEY}}',
    'resourceable_type' => $storefront->getMorphClass(),
    'resourceable_id' => $storefront->id,
    'is_preview' => false,
]);
EnvironmentVariable::forceCreate([
    'key' => 'COMBINED',
    'value' => 'prefix-{{team.API_KEY}}',
    'resourceable_type' => $storefront->getMorphClass(),
    'resourceable_id' => $storefront->id,
    'is_preview' => false,
]);
EnvironmentVariable::forceCreate([
    'key' => 'PROJECT_DB',
    'value' => '{{project.DB_HOST}}',
    'resourceable_type' => $storefront->getMorphClass(),
    'resourceable_id' => $storefront->id,
    'is_preview' => false,
]);
EnvironmentVariable::forceCreate([
    'key' => 'GONE_REF',
    'value' => '{{team.GONE}}',
    'resourceable_type' => $database->getMorphClass(),
    'resourceable_id' => $database->id,
    'is_preview' => false,
]);

a20SeedSession(A20_SESSION_ADMIN, A20_ADMIN, A20_TEAM);
a20SeedSession(A20_SESSION_MEMBER, A20_MEMBER, A20_TEAM);

foreach ([
    'teams', 'users', 'team_user', 'projects', 'environments', 'servers', 'server_settings',
    'standalone_dockers', 'applications', 'additional_destinations', 'services',
    'service_applications', 'service_databases', 'standalone_postgresqls', 'resource_links',
    'tags', 'shared_environment_variables', 'environment_variables', 'project_settings',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'session' => [
        'cookie' => config('session.cookie'),
        'admin' => A20_SESSION_ADMIN,
        'member' => A20_SESSION_MEMBER,
    ],
    'ids' => [
        'project' => 'a20-project-shop',
        'blog' => 'a20-project-blog',
        'bare' => 'a20-project-bare',
        'foreign' => 'a20-project-foreign',
        'production' => 'a20-env-production',
        'staging' => 'a20-env-staging',
        'server' => 'a20-server-main',
        'extra_server' => 'a20-server-extra',
        'storefront' => 'a20-app-storefront',
        'orders' => 'a20-app-orders',
        'service' => 'a20-service-stack',
        'database' => 'a20-db-shop',
        'tag_frontend' => 'a20-tag-frontend',
        'tag_backend' => 'a20-tag-backend',
        'link' => 'a20-link-storefront-db',
        'team' => A20_TEAM,
        'other_team' => A20_OTHER_TEAM,
        'admin' => A20_ADMIN,
        'member' => A20_MEMBER,
        'csrf' => A20_CSRF_TOKEN,
    ],
];
