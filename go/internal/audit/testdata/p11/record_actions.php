<?php

/**
 * Records one audit event with the real PHP auditLog helper, so the Go port
 * can be compared row for row.
 *
 * Usage:
 *   php record_actions.php /path/to/vendor/autoload.php < input.json
 *
 * Input: {"app_key": "...", "database": {...}, "event": "...", "level":
 * "info", "context": {...}, "actor": {...}, "request": {...}, "webhook":
 * {"provider": "github", "reason": "invalid_signature"}}. Prints the stored
 * row, decoded through the PHP model, as JSON.
 */

declare(strict_types=1);

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Pass the path to the PHP app's vendor/autoload.php as the first argument.\n");
    exit(1);
}

$input = json_decode(stream_get_contents(STDIN), true, 512, JSON_THROW_ON_ERROR);

putenv('APP_KEY='.$input['app_key']);
$_ENV['APP_KEY'] = $input['app_key'];
$_SERVER['APP_KEY'] = $input['app_key'];
$_ENV['APP_ENV'] = $_SERVER['APP_ENV'] = 'testing';

require $autoload;

$basePath = dirname($autoload, 2);
$app = require $basePath.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

config(['database.default' => 'pgsql']);
config(['database.connections.pgsql' => array_merge(
    config('database.connections.pgsql'),
    ['url' => null],
    $input['database']
)]);
Illuminate\Support\Facades\DB::purge('pgsql');

config(['cache.default' => 'array']);
config(['session.driver' => 'array']);
config(['logging.default' => 'stderr']);
config(['logging.channels.audit.path' => sys_get_temp_dir().'/coolify-p11-audit.log']);

$actor = $input['actor'] ?? null;
if (is_array($actor)) {
    $user = new App\Models\User;
    $user->forceFill([
        'id' => $actor['user_id'],
        'name' => $actor['name'],
        'email' => $actor['email'],
    ]);

    if (isset($actor['token_id'])) {
        $token = new App\Models\PersonalAccessToken;
        $token->forceFill([
            'id' => $actor['token_id'],
            'name' => $actor['token_name'],
            'team_id' => $actor['team_id'],
        ]);
        $user->withAccessToken($token);
    }

    Illuminate\Support\Facades\Auth::setUser($user);
}

$requestInput = $input['request'] ?? null;
if (is_array($requestInput)) {
    $server = [
        'REMOTE_ADDR' => $requestInput['ip'],
        'HTTP_USER_AGENT' => $requestInput['user_agent'],
    ];
    foreach ($requestInput['headers'] ?? [] as $name => $value) {
        $server['HTTP_'.strtoupper(str_replace('-', '_', $name))] = $value;
    }

    $request = Illuminate\Http\Request::create($requestInput['url'], $requestInput['method'], [], [], [], $server);
    $request->headers->set('User-Agent', $requestInput['user_agent']);
    $app->instance('request', $request);
}

if (isset($input['webhook'])) {
    auditLogWebhookFailure(
        $input['webhook']['provider'],
        $input['webhook']['reason'],
        $input['context'] ?? []
    );
} elseif (isset($input['changes'])) {
    App\Models\AuditEvent::recordModelMutation($input['event'], $input['context'] ?? [], $input['changes']);
} else {
    auditLog($input['event'], $input['context'] ?? [], $input['level'] ?? 'info');
}

$row = App\Models\AuditEvent::query()->latest('id')->first();
if ($row === null) {
    fwrite(STDERR, "The audit helper wrote no row.\n");
    exit(1);
}

$plain = [
    'team_id' => $row->team_id,
    'event' => $row->event,
    'source' => $row->source,
    'action' => $row->action,
    'level' => $row->level,
    'actor_type' => $row->actor_type,
    'actor_id' => $row->actor_id,
    'actor_name' => $row->actor_name,
    'actor_email' => $row->actor_email,
    'actor_token_id' => $row->actor_token_id,
    'actor_token_name' => $row->actor_token_name,
    'resource_type' => $row->resource_type,
    'resource_uuid' => $row->resource_uuid,
    'resource_name' => $row->resource_name,
    'description' => $row->description,
    'metadata' => $row->metadata,
    'changes' => $row->changes,
    'ip_address' => $row->ip_address,
    'user_agent' => $row->user_agent,
];

echo json_encode($plain, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR);
