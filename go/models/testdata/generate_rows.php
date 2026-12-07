<?php

/**
 * Builds the model rows the Go port must read, using the real PHP models and
 * their casts. The Go test inserts the raw attributes, reads them through its
 * models, compares the plain values, then asks verify_rows.php to read the
 * rows Go wrote back.
 *
 * Usage:
 *   php generate_rows.php /path/to/vendor/autoload.php > php_rows.json
 */

declare(strict_types=1);

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Pass the path to the PHP app's vendor/autoload.php as the first argument.\n");
    exit(1);
}

$appKey = 'base64:'.base64_encode(random_bytes(32));
putenv('APP_KEY='.$appKey);
$_ENV['APP_KEY'] = $appKey;
$_SERVER['APP_KEY'] = $appKey;
$_ENV['APP_ENV'] = $_SERVER['APP_ENV'] = 'testing';

require $autoload;

$basePath = dirname($autoload, 2);
$app = require $basePath.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

use App\Models\InstanceSettings;
use App\Models\PersonalAccessToken;
use App\Models\Team;
use App\Models\TeamInvitation;
use App\Models\User;

$createdAt = '2026-01-02 03:04:05';
$invitedAt = '2026-11-30 12:00:00';

$user = new User;
$user->forceFill([
    'id' => 7,
    'name' => 'Ada Lovelace',
    'email' => 'Ada@Example.COM',
    'email_verified_at' => $createdAt,
    'password' => password_hash('secret', PASSWORD_BCRYPT, ['cost' => 4]),
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'two_factor_secret' => 'JBSWY3DPEHPK3PXP',
    'force_password_reset' => true,
    'marketing_emails' => false,
    'current_team_id' => 9,
    'created_before_oauth_identities' => true,
    'created_by_invitation' => true,
]);

$team = new Team;
$team->forceFill([
    'id' => 9,
    'name' => 'Analytical Engines Team',
    'description' => 'Builds the engine',
    'personal_team' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'show_boarding' => true,
    'custom_server_limit' => 5,
    'is_mcp_server_enabled' => false,
    'is_build_server_fallback_enabled' => true,
    'avatar_path' => 'avatars/team.png',
    'is_two_factor_required' => true,
    'scan_images_on_new_servers' => true,
]);

$invitation = new TeamInvitation;
$invitation->forceFill([
    'id' => 3,
    'uuid' => 'invitationpublicid12345',
    'team_id' => 9,
    'email' => 'Invitee@Example.COM',
    'role' => 'member',
    'link' => 'https://coolify.example.com/invitations/invitationpublicid12345',
    'via' => 'link',
    'created_at' => $invitedAt,
    'updated_at' => $invitedAt,
    'access' => [
        ['type' => 'project', 'id' => 12],
        ['type' => 'environment', 'id' => 34],
    ],
]);

$token = new PersonalAccessToken;
$token->forceFill([
    'id' => 5,
    'tokenable_type' => 'App\\Models\\User',
    'tokenable_id' => 7,
    'name' => 'Deploy token',
    'token' => hash('sha256', 'plain-secret'),
    'team_id' => '9',
    'abilities' => ['read', 'write'],
    'last_used_at' => $createdAt,
    'expires_at' => '2027-01-02 03:04:05',
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'api_token_expiration_warning_sent_at' => null,
    'scopes' => [
        ['scope' => 'application', 'uuid' => '11111111-1111-1111-1111-111111111111'],
    ],
    'paused_at' => null,
]);

$settings = new InstanceSettings;
$settings->forceFill([
    'id' => 0,
    'fqdn' => 'https://coolify.example.com/some/path?query=1',
    'public_ipv4' => '203.0.113.10',
    'instance_name' => 'Analytical Engines',
    'is_registration_enabled' => true,
    'is_mcp_server_enabled' => true,
    'is_passkey_enabled' => false,
    'smtp_enabled' => true,
    'smtp_from_address' => 'smtp-from@example.com',
    'smtp_from_name' => 'Coolify Mailer',
    'smtp_recipients' => 'ops@example.com, alerts@example.com',
    'smtp_host' => 'smtp.example.com',
    'smtp_port' => 587,
    'smtp_encryption' => 'tls',
    'smtp_username' => 'smtp-user',
    'smtp_password' => 'smtp-secret',
    'smtp_timeout' => 30,
    'resend_enabled' => true,
    'resend_api_key' => 're_live_secret',
    'resend_from_address' => 'resend-from@example.com',
    'resend_from_name' => 'Coolify Resend',
    'notification_from_address' => 'notifications@example.com',
    'notification_from_name' => 'Coolify Notifications',
    'domain_connect_private_key' => 'domain-connect-secret',
    'webhook_allowed_internal_hosts' => ['10.0.0.5', 'redis.internal'],
    'webhook_allow_localhost' => true,
    'update_channel' => 'stable',
]);

$plain = static function (array $keys, $model): array {
    $values = [];
    foreach ($keys as $key) {
        $values[$key] = $model->{$key};
    }

    return $values;
};

$rows = [
    'users' => [
        'id' => 7,
        'raw' => $user->getAttributes(),
        'plain' => $plain([
            'name', 'email', 'password', 'two_factor_secret', 'force_password_reset',
            'marketing_emails', 'current_team_id', 'created_before_oauth_identities',
            'created_by_invitation',
        ], $user),
    ],
    'teams' => [
        'id' => 9,
        'raw' => $team->getAttributes(),
        'plain' => $plain([
            'name', 'description', 'personal_team', 'show_boarding', 'custom_server_limit',
            'is_mcp_server_enabled', 'is_build_server_fallback_enabled', 'avatar_path',
            'is_two_factor_required', 'scan_images_on_new_servers',
        ], $team),
    ],
    'team_user' => [
        'id' => 11,
        'raw' => [
            'id' => 11,
            'team_id' => 9,
            'user_id' => 7,
            'role' => 'owner',
            'access' => null,
            'created_at' => $createdAt,
            'updated_at' => $createdAt,
        ],
        'plain' => ['role' => 'owner'],
    ],
    'team_invitations' => [
        'id' => 3,
        'raw' => $invitation->getAttributes(),
        'plain' => $plain(['uuid', 'team_id', 'email', 'role', 'link', 'via', 'access'], $invitation),
    ],
    'personal_access_tokens' => [
        'id' => 5,
        'raw' => $token->getAttributes(),
        'plain' => $plain([
            'tokenable_type', 'tokenable_id', 'name', 'token', 'team_id',
            'abilities', 'scopes',
        ], $token),
    ],
    'instance_settings' => [
        'id' => 0,
        'raw' => $settings->getAttributes(),
        'plain' => $plain([
            'fqdn', 'public_ipv4', 'instance_name', 'is_registration_enabled',
            'is_mcp_server_enabled', 'is_passkey_enabled', 'smtp_enabled',
            'smtp_from_address', 'smtp_from_name', 'smtp_recipients', 'smtp_host',
            'smtp_port', 'smtp_encryption', 'smtp_username', 'smtp_password',
            'smtp_timeout', 'resend_enabled', 'resend_api_key', 'resend_from_address',
            'resend_from_name', 'notification_from_address', 'notification_from_name',
            'domain_connect_private_key', 'webhook_allowed_internal_hosts',
            'webhook_allow_localhost', 'update_channel',
        ], $settings),
    ],
];

echo json_encode(
    ['app_key' => $appKey, 'rows' => $rows],
    JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR
);
