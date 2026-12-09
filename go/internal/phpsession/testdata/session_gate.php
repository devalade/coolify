<?php

/**
 * Writes or reads one row of the PHP sessions table with the framework's own
 * session classes, so the Go store is checked against the real format.
 *
 * Usage: php session_gate.php <autoload> <write|read> <json>
 *
 * write: {dsn, app_key, id, password, attributes, flash}
 * read:  {dsn, app_key, id, cookie, cookie_name}
 *
 * Prints JSON: {attributes, cookie, user_id, last_activity, ip_address,
 * user_agent}.
 */

use Illuminate\Auth\SessionGuard;
use Illuminate\Container\Container;
use Illuminate\Contracts\Auth\Authenticatable;
use Illuminate\Contracts\Auth\Guard;
use Illuminate\Cookie\CookieValuePrefix;
use Illuminate\Database\Capsule\Manager as Capsule;
use Illuminate\Encryption\Encrypter;
use Illuminate\Session\DatabaseSessionHandler;
use Illuminate\Session\EncryptedStore;

$autoload = $argv[1] ?? '';
$mode = $argv[2] ?? '';
$args = json_decode($argv[3] ?? '{}', true);

if ($autoload === '' || ! is_file($autoload)) {
    fwrite(STDERR, "missing autoload\n");
    exit(2);
}

require $autoload;

$appKey = (string) $args['app_key'];
$rawKey = str_starts_with($appKey, 'base64:') ? base64_decode(substr($appKey, 7)) : $appKey;
$encrypter = new Encrypter($rawKey, 'AES-256-CBC');

$parts = parse_url((string) $args['dsn']);
$capsule = new Capsule();
$capsule->addConnection([
    'driver' => 'pgsql',
    'host' => $parts['host'],
    'port' => $parts['port'] ?? 5432,
    'database' => ltrim($parts['path'] ?? '', '/'),
    'username' => $parts['user'] ?? 'postgres',
    'password' => $parts['pass'] ?? '',
    'charset' => 'utf8',
    'prefix' => '',
    'schema' => 'public',
    'sslmode' => 'prefer',
]);
$capsule->setAsGlobal();
$connection = $capsule->getConnection();

$userId = (int) ($args['user_id'] ?? 42);
$container = new Container();
$container->instance(Guard::class, new class($userId) implements Guard
{
    public function __construct(private int $id) {}

    public function check(): bool { return true; }
    public function guest(): bool { return false; }
    public function user(): ?Authenticatable { return null; }
    public function id() { return $this->id; }
    public function validate(array $credentials = []): bool { return true; }
    public function hasUser(): bool { return true; }
    public function setUser(Authenticatable $user): static { return $this; }
});
$container->instance('request', new class
{
    public function ip(): string { return '203.0.113.7'; }
    public function header(string $name): string { return 'u000 session gate'; }
});

$name = (string) ($args['cookie_name'] ?? 'coolify_session');
$id = (string) $args['id'];
$handler = new DatabaseSessionHandler($connection, 'sessions', 10080, $container);
$store = new EncryptedStore($name, $handler, $encrypter, $id);

if ($mode === 'write') {
    $store->start();
    foreach ($args['attributes'] as $key => $value) {
        $store->put($key, $value);
    }
    foreach ($args['flash'] ?? [] as $key => $value) {
        $store->flash($key, $value);
    }
    // What SessionGuard::login puts in the session: the user ID under the
    // guard's key, and the password hash under the key its HMAC uses.
    $store->put('login_web_'.sha1(SessionGuard::class), $userId);
    $store->put('password_hash_web', hash_hmac('sha256', (string) $args['password'], $appKey));
    $store->save();

    $cookie = $encrypter->encrypt(CookieValuePrefix::create($name, $rawKey).$id, false);
} elseif ($mode === 'read') {
    $store->start();
    $cookie = null;
    if (! empty($args['cookie'])) {
        try {
            // PHP's SAPI decodes the cookie value the browser sends; Symfony
            // writes it rawurlencoded, so the test decodes it the same way.
            $decrypted = $encrypter->decrypt(urldecode((string) $args['cookie']), false);
            $cookie = CookieValuePrefix::validate($name, $decrypted, [$rawKey]);
        } catch (\Illuminate\Contracts\Encryption\DecryptException) {
            $cookie = null;
        }
    }
} else {
    fwrite(STDERR, "unknown mode\n");
    exit(2);
}

$row = $connection->table('sessions')->where('id', $id)->first();

echo json_encode([
    'attributes' => $store->all(),
    'cookie' => $cookie,
    'user_id' => $row->user_id ?? null,
    'last_activity' => $row->last_activity ?? null,
    'ip_address' => $row->ip_address ?? null,
    'user_agent' => $row->user_agent ?? null,
], JSON_THROW_ON_ERROR);
