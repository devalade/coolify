<?php

/**
 * Builds the M-15 model rows the Go port must read, using the real PHP models
 * and their casts. The Go test inserts the raw attributes, reads them through
 * its models, compares the plain values, then asks verify_rows.php to read the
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

use App\Models\AuditEvent;
use App\Models\IntegrationToken;
use App\Models\OauthIdentity;
use App\Models\OauthSetting;
use App\Models\Subscription;
use App\Models\Team;
use App\Models\User;

$createdAt = '2026-01-02 03:04:05';

$user = new User;
$user->forceFill([
    'id' => 7,
    'name' => 'Ada Lovelace',
    'email' => 'Ada@Example.COM',
    'password' => password_hash('secret', PASSWORD_BCRYPT, ['cost' => 4]),
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'current_team_id' => 9,
]);

$team = new Team;
$team->forceFill([
    'id' => 9,
    'name' => 'Analytical Engines Team',
    'description' => 'Builds the engine',
    'personal_team' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$token = new IntegrationToken;
$token->forceFill([
    'id' => 21,
    'uuid' => 'integrationtokenpublicid',
    'team_id' => 9,
    'provider' => 'cloudflare',
    'name' => 'Edge token',
    'token' => 'cf-secret',
    'capabilities' => ['dns', 'tunnel'],
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'metadata' => [
        'automatic_dns' => true,
        'proxied_dns' => true,
        'timeout' => 15,
    ],
]);

$identity = new OauthIdentity;
$identity->forceFill([
    'id' => 4,
    'user_id' => 7,
    'provider' => 'azure',
    'issuer' => 'https://login.microsoftonline.com/tid/v2.0',
    'provider_user_id' => 'azure-user-1',
    'email' => 'identity@example.com',
    'raw_claims' => ['sub' => 'azure-user-1', 'tid' => 'tid-1'],
    'last_login_at' => $createdAt,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$setting = new OauthSetting;
$setting->forceFill([
    'id' => 2,
    'provider' => 'oidc',
    'enabled' => true,
    'client_id' => 'client-123',
    'client_secret' => 'client-secret',
    'redirect_uri' => 'https://coolify.example.com/auth/oidc/callback',
    'tenant' => 'tenant-1',
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'base_url' => 'https://idp.example.com',
    'custom_label' => 'Company SSO',
    'scopes' => 'openid, email profile email',
    'allow_registration' => true,
    'require_email_verified' => false,
    'use_pkce' => true,
    'clock_skew_seconds' => 90,
    'auto_join_root_team' => true,
]);

$subscription = new Subscription;
$subscription->forceFill([
    'id' => 31,
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'stripe_invoice_paid' => false,
    'stripe_subscription_id' => 'sub_123',
    'stripe_customer_id' => 'cus_123',
    'stripe_cancel_at_period_end' => true,
    'stripe_plan_id' => 'price_dynamic_yearly',
    'stripe_feedback' => 'too-expensive',
    'stripe_comment' => 'Moving to self-hosted',
    'stripe_trial_already_ended' => true,
    'stripe_past_due' => true,
    'stripe_refunded_at' => '2026-02-03 04:05:06',
    'ended_at' => '2026-02-03 04:05:06',
    'stripe_checkout_reminder_sent_at' => '2026-02-04 05:06:07',
]);

$audit = new AuditEvent;
$audit->forceFill([
    'id' => 51,
    'team_id' => 9,
    'event' => 'application.deployment.started',
    'source' => 'system',
    'action' => 'started',
    'level' => 'info',
    'actor_type' => 'api_token',
    'actor_id' => 7,
    'actor_name' => 'Ada Lovelace',
    'actor_email' => 'ada@example.com',
    'actor_token_id' => 5,
    'actor_token_name' => 'Deploy token',
    'resource_type' => 'application',
    'resource_uuid' => 'app-uuid-1',
    'resource_name' => 'Analytics',
    'description' => 'Analytics Started',
    'metadata' => [
        'application_uuid' => 'app-uuid-1',
        'repository' => 'https://user:token@github.com/acme/analytics.git',
        'password' => 'hidden',
        'nested' => ['api_key' => 'secret', 'safe' => 'value'],
    ],
    'changes' => [
        'name' => ['old' => 'Old', 'new' => 'New'],
        'settings.memory' => ['old' => 512, 'new' => 1024],
    ],
    'ip_address' => '203.0.113.7',
    'user_agent' => 'Mozilla/5.0 (Macintosh)',
    'created_at' => '2026-03-04 05:06:07',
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
        'plain' => $plain(['name', 'email'], $user),
    ],
    'teams' => [
        'id' => 9,
        'raw' => $team->getAttributes(),
        'plain' => $plain(['name', 'description'], $team),
    ],
    'audit_events' => [
        'id' => 51,
        'raw' => $audit->getAttributes(),
        'plain' => $plain([
            'event', 'source', 'action', 'level', 'actor_type', 'actor_id',
            'actor_name', 'actor_email', 'actor_token_id', 'actor_token_name',
            'resource_type', 'resource_uuid', 'resource_name', 'description',
            'metadata', 'ip_address', 'user_agent', 'changes',
        ], $audit),
    ],
    'integration_tokens' => [
        'id' => 21,
        'raw' => $token->getAttributes(),
        'plain' => $plain(['uuid', 'team_id', 'provider', 'name', 'token', 'capabilities', 'metadata'], $token),
    ],
    'oauth_identities' => [
        'id' => 4,
        'raw' => $identity->getAttributes(),
        'plain' => $plain(['user_id', 'provider', 'issuer', 'provider_user_id', 'email', 'raw_claims'], $identity),
    ],
    'oauth_settings' => [
        'id' => 2,
        'raw' => $setting->getAttributes(),
        'plain' => $plain([
            'provider', 'enabled', 'client_id', 'client_secret', 'redirect_uri', 'tenant',
            'base_url', 'custom_label', 'scopes', 'allow_registration',
            'require_email_verified', 'use_pkce', 'clock_skew_seconds', 'auto_join_root_team',
        ], $setting),
    ],
    'subscriptions' => [
        'id' => 31,
        'raw' => $subscription->getAttributes(),
        'plain' => $plain([
            'team_id', 'stripe_invoice_paid', 'stripe_subscription_id', 'stripe_customer_id',
            'stripe_cancel_at_period_end', 'stripe_plan_id', 'stripe_feedback', 'stripe_comment',
            'stripe_trial_already_ended', 'stripe_past_due',
        ], $subscription),
    ],
];

echo json_encode(
    ['app_key' => $appKey, 'rows' => $rows],
    JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR
);
