<?php

/**
 * Builds the rendered Application and Container notifications with the real PHP
 * code, so the Go port is compared with PHP and not with a copy of its output.
 *
 * Usage:
 *   php generate.php /path/to/vendor/autoload.php > n05.json
 */

declare(strict_types=1);

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Pass the path to the PHP app's vendor/autoload.php as the first argument.\n");
    exit(1);
}

$_ENV['APP_ENV'] = $_SERVER['APP_ENV'] = 'testing';
require $autoload;

$basePath = dirname($autoload, 2);
$app = require $basePath.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\EmailNotificationSettings;
use App\Models\Environment;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Notifications\Application\DeploymentFailed;
use App\Notifications\Application\DeploymentSuccess;
use App\Notifications\Application\RestartLimitReached;
use App\Notifications\Application\StatusChanged;
use App\Notifications\Container\ContainerRestarted;
use App\Notifications\Dto\DiscordMessage;
use Illuminate\Notifications\Notification;

config([
    'app.url' => 'https://coolify.example.com',
]);

// base_url() reads the instance settings, so the fixture gives the test
// database the sentinel row that every Coolify instance has. The connection is
// forced to the in-memory SQLite database, so the script never writes to the
// application's database.
config([
    'database.default' => 'sqlite',
    'database.connections.sqlite.database' => ':memory:',
]);
Illuminate\Support\Facades\Schema::create('instance_settings', function ($table) {
    $table->increments('id');
    $table->string('fqdn')->nullable();
    $table->string('public_ipv4')->nullable();
    $table->string('public_ipv6')->nullable();
});
Illuminate\Support\Facades\DB::table('instance_settings')->insert([
    'id' => 0,
    'fqdn' => 'https://coolify.example.com',
]);

$sha = '0123456789abcdef0123456789abcdef01234567';
$deploymentUuid = 'deployment-uuid-1';

function makeApplication(array $attributes = [], ?object $source = null): Application
{
    $application = new Application;
    $application->forceFill(array_merge([
        'id' => 1,
        'uuid' => 'application-uuid',
        'name' => 'shop',
        'fqdn' => 'shop.example.com',
        'git_repository' => 'https://github.com/acme/shop.git',
        'git_branch' => 'main',
        'restart_count' => 4,
        'max_restart_count' => 5,
    ], $attributes));
    $application->setRelation('source', $source);
    $application->setRelation('settings', null);
    $application->setRelation('environment', makeEnvironment());

    return $application;
}

function makeEnvironment(): Environment
{
    $project = new Project;
    $project->forceFill(['id' => 1, 'uuid' => 'project-uuid', 'name' => 'Acme Platform']);

    $environment = new Environment;
    $environment->forceFill(['id' => 1, 'uuid' => 'environment-uuid', 'name' => 'Production']);
    $environment->setRelation('project', $project);

    return $environment;
}

function makePreview(Application $application, array $attributes = []): ApplicationPreview
{
    $preview = new ApplicationPreview;
    $preview->forceFill(array_merge([
        'id' => 7,
        'uuid' => 'preview-uuid',
        'pull_request_id' => 12,
        'fqdn' => 'pr-12.example.com',
        'restart_count' => 4,
        'max_restart_count' => 3,
        'application_id' => $application->id,
    ], $attributes));
    $preview->setRelation('application', $application);

    return $preview;
}

function makeDeployment(array $attributes = []): ApplicationDeploymentQueue
{
    global $deploymentUuid;

    $deployment = new ApplicationDeploymentQueue;
    $deployment->forceFill(array_merge([
        'id' => 1,
        'application_id' => '1',
        'deployment_uuid' => $deploymentUuid,
        'commit' => '0123456789abcdef0123456789abcdef01234567',
        'commit_message' => "Fix the checkout total\n\nKeep [markdown] *characters* in the commit body.",
        'status' => 'failed',
    ], $attributes));

    return $deployment;
}

/**
 * Discord keeps its fields private and in a different shape in its payload, so
 * read them directly to compare what the notification built.
 */
function discordFields(DiscordMessage $message): array
{
    $property = new ReflectionProperty(DiscordMessage::class, 'fields');
    $property->setAccessible(true);

    return $property->getValue($message);
}

function render(Notification $notification, ?object $notifiable = null): array
{
    $discord = $notification->toDiscord();
    $slack = $notification->toSlack();
    $pushover = $notification->toPushover();
    $mail = $notification->toMail($notifiable);

    return [
        'discord' => [
            'title' => $discord->title,
            'description' => $discord->description,
            'color' => $discord->color,
            'is_critical' => $discord->isCritical,
            'fields' => discordFields($discord),
        ],
        'slack' => [
            'title' => $slack->title,
            'description' => $slack->description,
            'color' => $slack->color,
        ],
        'telegram' => $notification->toTelegram(),
        'pushover' => [
            'title' => $pushover->title,
            'message' => $pushover->message,
            'level' => $pushover->level,
            'buttons' => $pushover->buttons,
        ],
        'webhook' => $notification->toWebhook(),
        'mail' => [
            'subject' => $mail->subject,
            'view' => $mail->view,
            'data' => $mail->viewData,
        ],
    ];
}

$email = new EmailNotificationSettings;
$email->forceFill(['deployment_commit_details_email_notifications' => true]);

$team = new Team;
$team->forceFill(['id' => 1, 'name' => 'Acme']);
$team->setRelation('emailNotificationSettings', $email);

$emailWithoutCommit = new EmailNotificationSettings;
$emailWithoutCommit->forceFill(['deployment_commit_details_email_notifications' => false]);
$teamWithoutCommit = new Team;
$teamWithoutCommit->forceFill(['id' => 1, 'name' => 'Acme']);
$teamWithoutCommit->setRelation('emailNotificationSettings', $emailWithoutCommit);

$scenarios = [];

$scenarios['deployment_failed'] = render(
    new DeploymentFailed(makeApplication(), $deploymentUuid, null, makeDeployment()),
    $team,
);

$previewApplication = makeApplication(['fqdn' => 'shop.example.com,www.example.com']);
$preview = makePreview($previewApplication);
$scenarios['deployment_failed_preview'] = render(
    new DeploymentFailed($previewApplication, 'deployment-uuid-2', $preview, makeDeployment([
        'deployment_uuid' => 'deployment-uuid-2',
        'commit' => 'abcdef0123456789abcdef0123456789abcdef01',
        'commit_message' => 'Deploy the preview',
    ])),
    $team,
);

$blockedDeployment = makeDeployment([
    'scan_gate_result' => [
        'blocked' => true,
        'headline' => "Deploy blocked: 2\tsecurity problems\nattackers are using (CVE-2025-1234)",
        'headline_plain' => 'Deploy blocked: this image has 2 security problems that attackers are using',
    ],
]);
$scenarios['deployment_failed_blocked'] = render(
    new DeploymentFailed(makeApplication(), $deploymentUuid, null, $blockedDeployment),
    $team,
);

$legacyBlockedDeployment = makeDeployment([
    'scan_gate_result' => [
        'blocked' => true,
        'headline' => 'Deploy blocked: this image has 3 security problems that attackers are using',
    ],
]);
$scenarios['deployment_failed_blocked_legacy'] = render(
    new DeploymentFailed(makeApplication(), $deploymentUuid, null, $legacyBlockedDeployment),
    $team,
);

$scenarios['deployment_failed_without_commit_details'] = render(
    new DeploymentFailed(makeApplication(), $deploymentUuid, null, makeDeployment()),
    $teamWithoutCommit,
);

$scenarios['deployment_success'] = render(
    new DeploymentSuccess(
        makeApplication(['fqdn' => ' shop.example.com , www.example.com ']),
        $deploymentUuid,
        null,
        makeDeployment(['status' => 'finished']),
    ),
    $team,
);

$scenarios['deployment_success_preview'] = render(
    new DeploymentSuccess($previewApplication, 'deployment-uuid-2', $preview, makeDeployment([
        'deployment_uuid' => 'deployment-uuid-2',
        'status' => 'finished',
    ])),
    $team,
);

$githubSource = new App\Models\GithubApp;
$githubSource->forceFill(['id' => 1, 'html_url' => 'https://github.com']);
$sourceApplication = makeApplication([
    'git_repository' => 'acme/shop',
    'fqdn' => null,
], $githubSource);
$scenarios['deployment_success_source_commit_link'] = render(
    new DeploymentSuccess($sourceApplication, $deploymentUuid, null, makeDeployment(['status' => 'finished'])),
    $team,
);

$sshApplication = makeApplication([
    'git_repository' => 'git@github.com:acme/ssh-shop.git',
    'fqdn' => null,
]);
$scenarios['deployment_success_ssh_commit_link'] = render(
    new DeploymentSuccess($sshApplication, $deploymentUuid, null, makeDeployment(['status' => 'finished'])),
    $team,
);

$scenarios['restart_limit_reached'] = render(
    new RestartLimitReached(makeApplication(['restart_count' => 5, 'max_restart_count' => 5])),
    $team,
);

$restartPreviewApplication = makeApplication(['max_restart_count' => 0]);
$scenarios['restart_limit_reached_preview'] = render(
    new RestartLimitReached(makePreview($restartPreviewApplication, ['restart_count' => 3, 'max_restart_count' => 3])),
    $team,
);

$scenarios['status_changed'] = render(
    new StatusChanged(makeApplication(['fqdn' => 'shop.example.com,www.example.com'])),
    $team,
);

$statusPreviewApplication = makeApplication(['fqdn' => 'shop.example.com']);
$scenarios['status_changed_preview'] = render(
    new StatusChanged(makePreview($statusPreviewApplication)),
    $team,
);

$server = new Server;
$server->forceFill(['id' => 1, 'uuid' => 'server-uuid', 'name' => 'production']);

$containerApplication = makeApplication();
$scenarios['container_restarted'] = render(
    new ContainerRestarted(
        'shop-container',
        $server,
        url: 'https://coolify.example.com/project/project-uuid/environment/environment-uuid/application/application-uuid',
        restartedResource: $containerApplication,
    ),
    $team,
);

$scenarios['container_restarted_without_url'] = render(
    new ContainerRestarted('coolify-proxy', $server),
    $team,
);

echo json_encode($scenarios, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR);
