<?php

/**
 * Records the HTTP exchanges and the results of the PHP git provider helpers
 * into the JSON fixtures the Go port replays.
 *
 * Run from the repository root:
 *   php go/internal/git/testdata/record.php
 *
 * It needs the PHP app's vendor directory. Every scenario runs the real
 * helper from bootstrap/helpers/{github,gitlab,gitea}.php against a scripted
 * HTTP client, so a fixture changes only when the PHP behavior changes.
 */

declare(strict_types=1);

require getenv('COOLIFY_VENDOR') ?: '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';

$basePath = getenv('COOLIFY_BASE_PATH') ?: dirname(__DIR__, 4);

$app = require $basePath.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

use App\Auth\GitlabProvider;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\PrivateKey;
use Carbon\CarbonImmutable;
use GuzzleHttp\Client as GuzzleClient;
use GuzzleHttp\Handler\MockHandler;
use GuzzleHttp\HandlerStack;
use GuzzleHttp\Middleware;
use GuzzleHttp\Psr7\Response as GuzzleResponse;
use Illuminate\Http\Request as HttpRequest;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Sleep;
use Illuminate\Support\Str;

config([
    'app.key' => 'base64:'.base64_encode('p13gitprovider0123456789abcdefgh'),
    'cache.default' => 'array',
]);

Sleep::fake();

// The PHP helpers read the wall clock with time(), which setTestNow() does not
// change. A whole-hour instant keeps the token expiry checks on both sides of
// the fixture generator in agreement.
$now = CarbonImmutable::now('UTC')->startOfHour();
CarbonImmutable::setTestNow($now);

$dir = __DIR__;
$keyPem = file_get_contents($dir.'/github_app_key.pem');

// App models whose save() keeps the recorded run off the database.
class P13GitlabApp extends GitlabApp
{
    public function save(array $options = []): bool
    {
        return true;
    }

    public function refresh(...$args): static
    {
        return $this;
    }
}

class P13GiteaApp extends GiteaApp
{
    public function save(array $options = []): bool
    {
        return true;
    }

    public function refresh(...$args): static
    {
        return $this;
    }
}

class P13GithubApp extends GithubApp
{
    public function save(array $options = []): bool
    {
        return true;
    }
}

class P13PrivateKey extends PrivateKey
{
    public function save(array $options = []): bool
    {
        return true;
    }
}

function p13Write(string $name, mixed $value): void
{
    global $dir;

    $json = json_encode($value, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
    file_put_contents($dir.'/'.$name, $json."\n");
    fwrite(STDERR, "wrote {$name}\n");
}

/** Request headers the port must reproduce; transport noise is dropped. */
function p13RequestHeaders(array $headers): array|object
{
    $dropped = ['user-agent', 'host', 'content-length', 'accept-encoding', 'connection'];

    $kept = [];
    foreach ($headers as $name => $values) {
        if (in_array(strtolower($name), $dropped, true)) {
            continue;
        }
        $kept[strtolower($name)] = is_array($values) ? end($values) : $values;
    }
    ksort($kept);

    return $kept === [] ? new stdClass : $kept;
}

/**
 * Runs $call against a scripted HTTP client and returns the recorded exchanges
 * and the result. Every queued response must be used.
 *
 * The fake is installed once: Laravel's Http::fake() merges callbacks instead
 * of replacing them, so the queue has to live in the script's globals.
 */
function p13Record(string $name, array $responses, callable $call): array
{
    $GLOBALS['p13Responses'] = $responses;
    $GLOBALS['p13Exchanges'] = [];

    $want = null;
    $error = null;
    try {
        $want = $call();
    } catch (Throwable $exception) {
        $error = $exception->getMessage();
    }

    $exchanges = $GLOBALS['p13Exchanges'];

    if (count($exchanges) !== count($responses)) {
        throw new RuntimeException("{$name}: used ".count($exchanges).' of '.count($responses).' queued responses');
    }

    return [
        'name' => $name,
        'exchanges' => $exchanges,
        'want' => $want,
        'error' => $error,
    ];
}

function p13InstallFake(): void
{
    $GLOBALS['p13Responses'] = [];
    $GLOBALS['p13Exchanges'] = [];

    Http::fake(function ($request) {
        $exchanges = $GLOBALS['p13Exchanges'];
        $spec = $GLOBALS['p13Responses'][count($exchanges)] ?? null;

        if ($spec === null) {
            throw new RuntimeException("unexpected request: {$request->method()} {$request->url()}");
        }

        $GLOBALS['p13Exchanges'][] = [
            'method' => $request->method(),
            'url' => $request->url(),
            'headers' => p13RequestHeaders($request->headers()),
            'body' => $request->body(),
            'status' => $spec['status'] ?? 200,
            'response_headers' => $spec['headers'] ?? [],
            'response_body' => $spec['body'] ?? '',
        ];

        return Http::response($spec['body'] ?? '', $spec['status'] ?? 200, $spec['headers'] ?? []);
    });
}

function p13Json(array $headers = []): array
{
    return ['Content-Type' => 'application/json'] + $headers;
}

p13InstallFake();

$githubDate = fn (int $offsetSeconds): string => $now->addSeconds($offsetSeconds)->format('D, d M Y H:i:s').' GMT';


$p13PrivateKey = P13PrivateKey::make([
    'private_key' => $keyPem,
    'name' => 'github-app-acme',
    'team_id' => 1,
]);

function p13Github(array $attributes, ?PrivateKey $key = null): GithubApp
{
    $app = GithubApp::make($attributes + ['team_id' => 1]);
    $app->setRelation('privateKey', $key);

    return $app;
}

function p13GithubSync(array $attributes, ?PrivateKey $key = null): GithubApp
{
    $app = P13GithubApp::make($attributes + ['team_id' => 1]);
    $app->setRelation('privateKey', $key);

    return $app;
}

// ---------------------------------------------------------------------------
// GitHub: URL, path and key helpers (no HTTP)
// ---------------------------------------------------------------------------

$githubUrls = [];
$urlInputs = [
    null,
    '',
    '   ',
    'https://github.com/acme/app',
    'https://github.com/acme/app.git',
    'HTTP://GitHub.COM/acme/app',
    'https://acme.ghe.com/acme/app',
    'https://api.acme.ghe.com/',
    'https://github.example.com:8443/acme/app',
    'git@github.com:acme/app.git',
    'github.com/acme/app',
    'not a url',
];

$githubUrls['url_host'] = array_map(fn (?string $input): array => [
    'input' => (string) $input,
    'want' => (string) githubUrlHost($input),
], $urlInputs);

$githubUrls['url_origin'] = array_map(function (?string $input): array {
    $error = '';
    try {
        $want = githubUrlOrigin((string) $input);
    } catch (Throwable $exception) {
        $want = '';
        $error = $exception->getMessage();
    }

    return ['input' => (string) $input, 'want' => $want, 'error' => $error];
}, $urlInputs);

$githubUrls['dot_com_host'] = array_map(fn (?string $input): array => [
    'input' => (string) $input,
    'want' => isGithubDotComHost($input),
], $urlInputs);

$githubUrls['ghe_dot_com_host'] = array_map(fn (?string $input): array => [
    'input' => (string) $input,
    'want' => isGheDotComHost($input),
], $urlInputs);

$githubUrls['cloud_family_host'] = array_map(fn (?string $input): array => [
    'input' => (string) $input,
    'want' => isGithubCloudFamilyHost($input),
], $urlInputs);

$githubUrls['enterprise_server_host'] = array_map(fn (?string $input): array => [
    'input' => (string) $input,
    'want' => isGithubEnterpriseServerHost($input),
], $urlInputs);

$githubUrls['api_url'] = array_map(fn (?string $input): array => [
    'input' => (string) $input,
    'want' => githubApiUrlFromHtmlUrl((string) $input),
], array_values(array_filter($urlInputs, fn (?string $input): bool => is_string(githubUrlHost($input)))));

$organizationInputs = [null, '', '   ', 'acme', '/acme/', ' /acme/platform/ ', "acme\n", 'acme//'];
$githubUrls['normalize_organization'] = array_map(fn (?string $input): array => [
    'input' => (string) $input,
    'want' => (string) normalizeGithubOrganization($input),
], $organizationInputs);

$segmentInputs = ['acme', 'my app', 'a/b', 'naïve', 'a+b', 'acme.app', 'x:y', '100%'];
$githubUrls['encode_segment'] = array_map(fn (string $input): array => [
    'input' => $input,
    'want' => encodeGithubPathSegment($input),
], $segmentInputs);

$kebabInputs = ['My App', 'myApp', 'my_app', 'API Client', 'acme', 'My-App Name', 'HTTPServer2'];
$githubUrls['kebab'] = array_map(fn (string $input): array => [
    'input' => $input,
    'want' => Str::kebab($input),
], $kebabInputs);

$installationSources = [
    ['name' => 'Acme App', 'html_url' => 'https://github.com', 'organization' => null],
    ['name' => 'Acme App', 'html_url' => 'https://github.com/', 'organization' => 'acme'],
    ['name' => 'myApp', 'html_url' => 'https://acme.ghe.com', 'organization' => 'Acme/Platform/'],
    ['name' => 'myApp', 'html_url' => 'https://acme.ghe.com', 'organization' => null],
    ['name' => 'Coolify App', 'html_url' => 'https://github.example.com:8443', 'organization' => 'acme'],
];

$githubUrls['installation_path'] = array_map(function (array $attributes): array {
    $source = p13Github([
        'name' => $attributes['name'],
        'html_url' => $attributes['html_url'],
        'api_url' => 'https://api.github.com',
        'organization' => $attributes['organization'],
    ]);

    $url = getInstallationPath($source);
    parse_str((string) parse_url($url, PHP_URL_QUERY), $query);

    return [
        'name' => $attributes['name'],
        'html_url' => $attributes['html_url'],
        'organization' => $attributes['organization'],
        'state' => $query['state'] ?? '',
        'want' => $url,
    ];
}, $installationSources);

$githubUrls['permissions_path'] = array_map(function (array $attributes): array {
    $source = p13Github([
        'name' => $attributes['name'],
        'html_url' => $attributes['html_url'],
        'organization' => $attributes['organization'],
    ]);

    return [
        'name' => $attributes['name'],
        'html_url' => $attributes['html_url'],
        'organization' => $attributes['organization'],
        'want' => getPermissionsPath($source),
    ];
}, $installationSources);

$githubUrls['private_key_belongs'] = array_map(function (array $case): array {
    $key = PrivateKey::make(['private_key' => $case['pem'], 'team_id' => $case['key_team_id']]);
    $source = p13Github(['api_url' => 'https://api.github.com', 'team_id' => $case['app_team_id']], $key);

    return [
        'key_team_id' => $case['key_team_id'],
        'app_team_id' => $case['app_team_id'],
        'no_key' => $case['no_key'],
        'want' => $case['no_key'] ? githubAppPrivateKey($source) === null : githubAppPrivateKey($source) !== null,
    ];
}, [
    ['pem' => $keyPem, 'key_team_id' => 1, 'app_team_id' => 1, 'no_key' => false],
    ['pem' => $keyPem, 'key_team_id' => 1, 'app_team_id' => 2, 'no_key' => false],
    ['pem' => $keyPem, 'key_team_id' => 2, 'app_team_id' => 1, 'no_key' => false],
    ['pem' => $keyPem, 'key_team_id' => 1, 'app_team_id' => 1, 'no_key' => true],
]);

p13Write('github_urls.json', $githubUrls);

// ---------------------------------------------------------------------------
// GitHub: HTTP helpers
// ---------------------------------------------------------------------------

$github = ['now' => $now->toIso8601ZuluString(), 'scenarios' => []];

$acmeAttributes = [
    'name' => 'Acme App',
    'api_url' => 'https://api.github.com',
    'html_url' => 'https://github.com',
    'app_id' => 123456,
    'installation_id' => 424242,
    'is_public' => false,
    'private_key_id' => 7,
];

// A fresh model per scenario: GithubApp caches its installation token in memory.
$acmeApp = fn (): GithubApp => p13Github($acmeAttributes, $p13PrivateKey);
$acme = $acmeApp();

$public = p13Github([
    'name' => 'Acme Public',
    'api_url' => 'https://api.github.com',
    'html_url' => 'https://github.com',
    'is_public' => true,
]);

$github['scenarios'][] = ['kind' => 'app_jwt', 'name' => 'app_jwt', 'app_id' => 123456] + p13Record(
    'app_jwt',
    [],
    fn (): string => generateGithubJwt($acmeApp())
) + ['app' => ['name' => 'Acme App', 'api_url' => 'https://api.github.com', 'team_id' => 1, 'app_id' => 123456], 'key_team_id' => 1];

$github['scenarios'][] = ['kind' => 'app_jwt', 'name' => 'app_jwt_public_app'] + p13Record(
    'app_jwt_public_app',
    [],
    fn (): string => generateGithubAppJwt($keyPem, '987654')
) + ['app_id' => 987654, 'app' => ['name' => 'Acme App', 'api_url' => 'https://api.github.com', 'team_id' => 1], 'key_team_id' => 1];

$github['scenarios'][] = ['kind' => 'installation_token', 'name' => 'installation_token'] + p13Record(
    'installation_token',
    [[
        'body' => '{"token":"ghs_recordedtoken","expires_at":"2026-12-07T11:00:00Z"}',
        'headers' => p13Json(),
    ]],
    fn (): string => generateGithubToken($acmeApp(), 'installation')
) + ['app' => ['name' => 'Acme App', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'app_id' => 123456, 'installation_id' => 424242, 'team_id' => 1], 'key_team_id' => 1];

$github['scenarios'][] = ['kind' => 'installation_token', 'name' => 'installation_token_not_found'] + p13Record(
    'installation_token_not_found',
    [[
        'body' => '{"message":"Not Found"}',
        'status' => 404,
        'headers' => p13Json(),
    ]],
    fn (): string => generateGithubToken($acmeApp(), 'installation')
) + ['app' => ['name' => 'Acme App', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'app_id' => 123456, 'installation_id' => 424242, 'team_id' => 1], 'key_team_id' => 1];

$github['scenarios'][] = ['kind' => 'installation_token', 'name' => 'installation_token_retries_server_error'] + p13Record(
    'installation_token_retries_server_error',
    [
        ['body' => '{"message":"Server Error"}', 'status' => 502, 'headers' => p13Json()],
        ['body' => '{"message":"Server Error"}', 'status' => 503, 'headers' => p13Json()],
        ['body' => '{"token":"ghs_afterretry"}', 'headers' => p13Json()],
    ],
    fn (): string => generateGithubToken($acmeApp(), 'installation')
) + ['app' => ['name' => 'Acme App', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'app_id' => 123456, 'installation_id' => 424242, 'team_id' => 1], 'key_team_id' => 1];

$commitBody = '{"sha":"abc123","commit":{"message":"Fix the thing","author":{"name":"Alade"}}}';

$github['scenarios'][] = ['kind' => 'api', 'name' => 'api_public_get'] + p13Record(
    'api_public_get',
    [[
        'body' => $commitBody,
        'headers' => p13Json(['X-RateLimit-Remaining' => '4999', 'X-RateLimit-Reset' => '1792000000']),
    ]],
    fn (): array => githubApi($public, '/repos/acme/app/commits/abc123')
) + ['app' => ['name' => 'Acme Public', 'api_url' => 'https://api.github.com', 'is_public' => true, 'team_id' => 1], 'endpoint' => '/repos/acme/app/commits/abc123'];

$github['scenarios'][] = ['kind' => 'api', 'name' => 'api_private_get_with_installation_token'] + p13Record(
    'api_private_get_with_installation_token',
    [
        ['body' => '{"token":"ghs_installation"}', 'headers' => p13Json()],
        [
            'body' => $commitBody,
            'headers' => p13Json(['X-RateLimit-Remaining' => '5000', 'X-RateLimit-Reset' => '1792000000']),
        ],
    ],
    fn (): array => githubApi($acmeApp(), '/repos/acme/app/commits/abc123')
) + ['app' => ['name' => 'Acme App', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'app_id' => 123456, 'installation_id' => 424242, 'team_id' => 1], 'key_team_id' => 1, 'endpoint' => '/repos/acme/app/commits/abc123'];

$github['scenarios'][] = ['kind' => 'api', 'name' => 'api_get_retries_server_error'] + p13Record(
    'api_get_retries_server_error',
    [
        ['body' => '{"message":"Server Error"}', 'status' => 500, 'headers' => p13Json()],
        [
            'body' => $commitBody,
            'headers' => p13Json(['X-RateLimit-Remaining' => '4998']),
        ],
    ],
    fn (): array => githubApi($public, '/repos/acme/app/commits/abc123')
) + ['app' => ['name' => 'Acme Public', 'api_url' => 'https://api.github.com', 'is_public' => true, 'team_id' => 1], 'endpoint' => '/repos/acme/app/commits/abc123'];

$github['scenarios'][] = ['kind' => 'api', 'name' => 'api_post_does_not_retry'] + p13Record(
    'api_post_does_not_retry',
    [
        ['body' => '{"token":"ghs_installation"}', 'headers' => p13Json()],
        [
            'body' => '{"message":"Server Error"}',
            'status' => 500,
            'headers' => p13Json(['X-RateLimit-Reset' => '1792000000', 'X-RateLimit-Remaining' => '42']),
        ],
    ],
    fn (): array => githubApi($acmeApp(), '/repos/acme/app/issues/1/comments', 'post', ['body' => 'Deployed'])
) + ['app' => ['name' => 'Acme App', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'app_id' => 123456, 'installation_id' => 424242, 'team_id' => 1], 'key_team_id' => 1, 'endpoint' => '/repos/acme/app/issues/1/comments', 'method' => 'post', 'data' => ['body' => 'Deployed']];

$github['scenarios'][] = ['kind' => 'api', 'name' => 'api_failure_message'] + p13Record(
    'api_failure_message',
    [[
        'body' => '{"message":"Not Found"}',
        'status' => 404,
        'headers' => p13Json(['X-RateLimit-Remaining' => '0', 'X-RateLimit-Reset' => '1792000000']),
    ]],
    fn (): array => githubApi($public, '/repos/acme/app/commits/missing')
) + ['app' => ['name' => 'Acme Public', 'api_url' => 'https://api.github.com', 'is_public' => true, 'team_id' => 1], 'endpoint' => '/repos/acme/app/commits/missing'];

$github['scenarios'][] = ['kind' => 'repositories_page', 'name' => 'repositories_page'] + p13Record(
    'repositories_page',
    [[
        'body' => '{"total_count":2,"repositories":[{"id":1,"name":"app","full_name":"acme/app","private":true,"html_url":"https://github.com/acme/app"},{"id":2,"name":"web","full_name":"acme/web","private":false,"html_url":"https://github.com/acme/web"}]}',
        'headers' => p13Json(),
    ]],
    fn (): array => loadRepositoryByPage($public, 'ghs_token', 1)
) + ['app' => ['name' => 'Acme Public', 'api_url' => 'https://api.github.com', 'is_public' => true, 'team_id' => 1], 'token' => 'ghs_token', 'page' => 1];

$github['scenarios'][] = ['kind' => 'repositories_page', 'name' => 'repositories_page_empty'] + p13Record(
    'repositories_page_empty',
    [['body' => '{"total_count":0,"repositories":[]}', 'headers' => p13Json()]],
    fn (): array => loadRepositoryByPage($public, 'ghs_token', 3)
) + ['app' => ['name' => 'Acme Public', 'api_url' => 'https://api.github.com', 'is_public' => true, 'team_id' => 1], 'token' => 'ghs_token', 'page' => 3];

$github['scenarios'][] = ['kind' => 'repositories_page', 'name' => 'repositories_page_rate_limited'] + p13Record(
    'repositories_page_rate_limited',
    [[
        'body' => '{"message":"API rate limit exceeded for 203.0.113.9."}',
        'status' => 403,
        'headers' => p13Json(['X-RateLimit-Remaining' => '0', 'Retry-After' => '120', 'X-GitHub-Request-Id' => 'E1A2:3F4'],
        ),
    ]],
    fn (): array => loadRepositoryByPage($public, 'ghs_token', 1)
) + ['app' => ['name' => 'Acme Public', 'api_url' => 'https://api.github.com', 'is_public' => true, 'team_id' => 1], 'token' => 'ghs_token', 'page' => 1];

$github['scenarios'][] = ['kind' => 'commit_range_files', 'name' => 'commit_range_files'] + p13Record(
    'commit_range_files',
    [[
        'body' => '{"files":[{"filename":"src/a.php","previous_filename":null},{"filename":"src/b.php","previous_filename":"src/old-b.php"},{"filename":"src/a.php","previous_filename":null}],"total_commits":2}',
        'headers' => p13Json(),
    ]],
    fn (): ?array => getGithubCommitRangeFiles($public, 'acme', 'app', 'before1', 'after1')
) + ['app' => ['name' => 'Acme Public', 'api_url' => 'https://api.github.com', 'is_public' => true, 'team_id' => 1], 'owner' => 'acme', 'repo' => 'app', 'before' => 'before1', 'after' => 'after1'];

$github['scenarios'][] = ['kind' => 'commit_range_files', 'name' => 'commit_range_files_truncated'] + p13Record(
    'commit_range_files_truncated',
    [[
        'body' => json_encode(['files' => array_map(fn (int $i): array => ['filename' => "src/f{$i}.php"], range(1, 300))]),
        'headers' => p13Json(),
    ]],
    fn (): ?array => getGithubCommitRangeFiles($public, 'acme', 'app', 'before1', 'after1')
) + ['app' => ['name' => 'Acme Public', 'api_url' => 'https://api.github.com', 'is_public' => true, 'team_id' => 1], 'owner' => 'acme', 'repo' => 'app', 'before' => 'before1', 'after' => 'after1'];

$github['scenarios'][] = ['kind' => 'commit_message', 'name' => 'commit_message'] + p13Record(
    'commit_message',
    [['body' => '{"commit":{"message":"Initial import"}}', 'headers' => p13Json()]],
    fn (): ?string => getGithubCommitMessage($public, 'acme', 'app', 'abc123')
) + ['app' => ['name' => 'Acme Public', 'api_url' => 'https://api.github.com', 'is_public' => true, 'team_id' => 1], 'owner' => 'acme', 'repo' => 'app', 'sha' => 'abc123'];

$github['scenarios'][] = ['kind' => 'commit_message', 'name' => 'commit_message_head_sha'] + p13Record(
    'commit_message_head_sha',
    [],
    fn (): ?string => getGithubCommitMessage($public, 'acme', 'app', 'HEAD')
) + ['app' => ['name' => 'Acme Public', 'api_url' => 'https://api.github.com', 'is_public' => true, 'team_id' => 1], 'owner' => 'acme', 'repo' => 'app', 'sha' => 'HEAD'];

$github['scenarios'][] = ['kind' => 'pull_request_files', 'name' => 'pull_request_files'] + p13Record(
    'pull_request_files',
    [
        [
            'body' => json_encode(array_map(fn (int $i): array => ['filename' => "src/p1-f{$i}.php"], range(1, 100))),
            'headers' => p13Json(),
        ],
        [
            'body' => json_encode(array_map(fn (int $i): array => ['filename' => "src/p2-f{$i}.php"], range(1, 2))),
            'headers' => p13Json(),
        ],
    ],
    fn (): ?array => getGithubPullRequestFiles($public, 'acme', 'app', 77)
) + ['app' => ['name' => 'Acme Public', 'api_url' => 'https://api.github.com', 'is_public' => true, 'team_id' => 1], 'owner' => 'acme', 'repo' => 'app', 'pull_request' => 77];

$acmeSync = p13GithubSync([
    'name' => 'Acme App',
    'api_url' => 'https://api.github.com',
    'html_url' => 'https://github.com',
    'app_id' => 123456,
    'private_key_id' => 7,
], $p13PrivateKey);

$github['scenarios'][] = ['kind' => 'app_slug', 'name' => 'app_slug'] + p13Record(
    'app_slug',
    [['body' => '{"slug":"acme-coolify","name":"Acme Coolify"}', 'headers' => p13Json()]],
    fn (): ?string => syncGithubAppName($acmeSync, true)
) + ['app' => ['name' => 'Acme App', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'app_id' => 123456, 'private_key_id' => 7, 'team_id' => 1], 'key_team_id' => 1];

$acmeSyncClock = p13GithubSync([
    'name' => 'Acme App',
    'api_url' => 'https://api.github.com',
    'html_url' => 'https://github.com',
    'app_id' => 123456,
    'private_key_id' => 7,
], $p13PrivateKey);

$github['scenarios'][] = ['kind' => 'app_slug', 'name' => 'app_slug_clock_skew'] + p13Record(
    'app_slug_clock_skew',
    [[
        'body' => '{"message":"Bad credentials"}',
        'status' => 401,
        'headers' => p13Json(['Date' => $githubDate(180)]),
    ]],
    fn (): ?string => syncGithubAppName($acmeSyncClock, true)
) + ['app' => ['name' => 'Acme App', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'app_id' => 123456, 'private_key_id' => 7, 'team_id' => 1], 'key_team_id' => 1];

$rateLimitCases = [
    ['name' => 'rate_limit_retry_after', 'status' => 403, 'headers' => p13Json(['Retry-After' => '30']), 'body' => '{"message":"You have exceeded a secondary rate limit."}'],
    ['name' => 'rate_limit_reset', 'status' => 403, 'headers' => p13Json(['X-RateLimit-Remaining' => '0', 'X-RateLimit-Reset' => '1792000000']), 'body' => '{"message":"API rate limit exceeded"}'],
    ['name' => 'rate_limit_default_minute', 'status' => 429, 'headers' => p13Json(['X-RateLimit-Remaining' => '0']), 'body' => '{"message":"Too many requests"}'],
    ['name' => 'rate_limit_message_word', 'status' => 403, 'headers' => p13Json(['X-RateLimit-Remaining' => '12']), 'body' => '{"message":"You have exceeded a secondary rate limit."}'],
    ['name' => 'rate_limit_request_id', 'status' => 403, 'headers' => p13Json(['X-RateLimit-Remaining' => '0', 'X-RateLimit-Reset' => '1792000000', 'X-GitHub-Request-Id' => 'A1B2:C3D4']), 'body' => '{"message":"API rate limit exceeded"}'],
    ['name' => 'not_rate_limit', 'status' => 403, 'headers' => p13Json(['X-RateLimit-Remaining' => '12']), 'body' => '{"message":"Resource not accessible by integration"}'],
    ['name' => 'not_rate_limit_success', 'status' => 200, 'headers' => p13Json(['X-RateLimit-Remaining' => '0']), 'body' => '{"ok":true}'],
];

foreach ($rateLimitCases as $case) {
    $response = p13Record($case['name'], [[
        'body' => $case['body'],
        'status' => $case['status'],
        'headers' => $case['headers'],
    ]], fn () => githubRateLimitMessage(Http::get('https://api.github.com/rate_limit')));

    $github['scenarios'][] = ['kind' => 'rate_limit_message', 'name' => $case['name'], 'want' => $response['want']] + $response;
}

$clockCases = [
    ['name' => 'clock_in_sync', 'headers' => ['Date' => $githubDate(0)]],
    ['name' => 'clock_skewed', 'headers' => ['Date' => $githubDate(180)]],
    ['name' => 'clock_skewed_backwards', 'headers' => ['Date' => $githubDate(-60)]],
    ['name' => 'clock_missing_date', 'headers' => []],
    ['name' => 'clock_unparseable_date', 'headers' => ['Date' => 'not a date']],
];

foreach ($clockCases as $case) {
    $response = p13Record($case['name'], [[
        'status' => 401,
        'body' => '{"message":"Bad credentials"}',
        'headers' => p13Json($case['headers']),
    ]], function () use ($case) {
        $httpResponse = Http::get('https://api.github.com/app');
        assertGithubClockInSync($httpResponse);

        return '';
    });

    $github['scenarios'][] = ['kind' => 'clock_in_sync', 'name' => $case['name']] + $response;
}

p13Write('github_http.json', $github);

// ---------------------------------------------------------------------------
// GitLab
// ---------------------------------------------------------------------------

$gitlab = ['now' => $now->toIso8601ZuluString(), 'scenarios' => []];

function p13Gitlab(array $attributes): P13GitlabApp
{
    $source = P13GitlabApp::make($attributes + ['team_id' => 1, 'is_public' => false]);
    $source->exists = true;

    return $source;
}

$gitlabBase = [
    'name' => 'Acme GitLab',
    'html_url' => 'https://gitlab.com',
    'api_url' => 'https://gitlab.com',
    'client_id' => 'gitlab-client-id',
    'client_secret' => 'gitlab-client-secret',
    'redirect_uri' => 'https://coolify.example.com/auth/gitlab/callback',
];

$gitlabTokens = function (GitlabApp $source): array {
    $at = time();

    return [
        'access_token' => $source->access_token,
        'refresh_token' => $source->refresh_token,
        'expires_at' => (int) $source->expires_at,
        // time() is the clock the PHP helper stores the new expiry with, so a
        // refresh always lands on now + expires_in, whatever this hour is.
        'expires_in' => (int) $source->expires_at - $at,
    ];
};

$fresh = p13Gitlab($gitlabBase + [
    'access_token' => 'old-access',
    'refresh_token' => 'old-refresh',
    'expires_at' => $now->timestamp + 7200,
]);

$gitlab['scenarios'][] = ['kind' => 'refresh', 'name' => 'refresh_fresh_token'] + p13Record(
    'refresh_fresh_token',
    [],
    function () use ($fresh, $gitlabTokens): array {
        refreshGitlabToken($fresh);

        return $gitlabTokens($fresh);
    }
) + ['app' => $gitlabBase + ['access_token' => 'old-access', 'refresh_token' => 'old-refresh', 'expires_at' => $now->timestamp + 7200]];

$staleAttributes = $gitlabBase + [
    'access_token' => 'expired-access',
    'refresh_token' => 'expired-refresh',
    'expires_at' => $now->timestamp - 86400,
];

$gitlab['scenarios'][] = ['kind' => 'refresh', 'name' => 'refresh_expired_token'] + p13Record(
    'refresh_expired_token',
    [[
        'body' => '{"access_token":"new-access","refresh_token":"new-refresh","token_type":"Bearer","expires_in":7200,"scope":"api"}',
        'headers' => p13Json(),
    ]],
    function () use ($staleAttributes, $gitlabTokens): array {
        $source = p13Gitlab($staleAttributes);
        refreshGitlabToken($source);

        return $gitlabTokens($source);
    }
) + ['app' => $staleAttributes];

$gitlab['scenarios'][] = ['kind' => 'refresh', 'name' => 'refresh_without_expiry_uses_default'] + p13Record(
    'refresh_without_expiry_uses_default',
    [[
        'body' => '{"access_token":"new-access","refresh_token":"new-refresh","token_type":"Bearer"}',
        'headers' => p13Json(),
    ]],
    function () use ($staleAttributes, $gitlabTokens): array {
        $source = p13Gitlab($staleAttributes);
        refreshGitlabToken($source);

        return $gitlabTokens($source);
    }
) + ['app' => $staleAttributes];

$noExpiryAttributes = $gitlabBase + [
    'access_token' => 'no-expiry-access',
    'refresh_token' => 'no-expiry-refresh',
    'expires_at' => null,
];

$gitlab['scenarios'][] = ['kind' => 'refresh', 'name' => 'refresh_without_expiry_value'] + p13Record(
    'refresh_without_expiry_value',
    [[
        'body' => '{"access_token":"new-access","refresh_token":"new-refresh","expires_in":7200}',
        'headers' => p13Json(),
    ]],
    function () use ($noExpiryAttributes, $gitlabTokens): array {
        $source = p13Gitlab($noExpiryAttributes);
        refreshGitlabToken($source);

        return $gitlabTokens($source);
    }
) + ['app' => $noExpiryAttributes];

$gitlab['scenarios'][] = ['kind' => 'refresh', 'name' => 'refresh_without_refresh_token'] + p13Record(
    'refresh_without_refresh_token',
    [],
    function () use ($gitlabBase, $gitlabTokens, $now): array {
        $source = p13Gitlab($gitlabBase + ['access_token' => 'expired-access', 'refresh_token' => null, 'expires_at' => $now->timestamp - 10]);
        refreshGitlabToken($source);

        return $gitlabTokens($source);
    }
) + ['app' => $gitlabBase + ['access_token' => 'expired-access', 'refresh_token' => null, 'expires_at' => $now->timestamp - 10]];

$gitlab['scenarios'][] = ['kind' => 'refresh', 'name' => 'refresh_rejected'] + p13Record(
    'refresh_rejected',
    [[
        'body' => '{"error":"invalid_grant","error_description":"The provided authorization grant is invalid, expired, or revoked"}',
        'status' => 400,
        'headers' => p13Json(),
    ]],
    function () use ($staleAttributes, $gitlabTokens): array {
        $source = p13Gitlab($staleAttributes);
        refreshGitlabToken($source);

        return $gitlabTokens($source);
    }
) + ['app' => $staleAttributes];

$gitlabApiAttributes = $gitlabBase + [
    'access_token' => 'api-access',
    'refresh_token' => 'api-refresh',
    'expires_at' => $now->timestamp + 7200,
];

$gitlab['scenarios'][] = ['kind' => 'api', 'name' => 'api_get'] + p13Record(
    'api_get',
    [[
        'body' => '[{"id":1,"name":"app"},{"id":2,"name":"web"}]',
        'headers' => p13Json(['X-Total' => '7']),
    ]],
    function () use ($gitlabApiAttributes): array {
        return gitlabApi(p13Gitlab($gitlabApiAttributes), '/projects');
    }
) + ['app' => $gitlabApiAttributes, 'endpoint' => '/projects'];

$gitlab['scenarios'][] = ['kind' => 'api', 'name' => 'api_post'] + p13Record(
    'api_post',
    [[
        'body' => '{"id":9,"title":"Deployed"}',
        'headers' => p13Json(['X-Total' => '0']),
    ]],
    function () use ($gitlabApiAttributes): array {
        return gitlabApi(p13Gitlab($gitlabApiAttributes), '/projects/1/merge_requests', 'post', ['title' => 'Deployed']);
    }
) + ['app' => $gitlabApiAttributes, 'endpoint' => '/projects/1/merge_requests', 'method' => 'post', 'data' => ['title' => 'Deployed']];

$gitlab['scenarios'][] = ['kind' => 'api', 'name' => 'api_failure'] + p13Record(
    'api_failure',
    [
        ['body' => '{"message":"404 Project Not Found"}', 'status' => 404, 'headers' => p13Json()],
        ['body' => '{"message":"404 Project Not Found"}', 'status' => 404, 'headers' => p13Json()],
        ['body' => '{"message":"404 Project Not Found"}', 'status' => 404, 'headers' => p13Json()],
    ],
    function () use ($gitlabApiAttributes): array {
        return gitlabApi(p13Gitlab($gitlabApiAttributes), '/projects/404');
    }
) + ['app' => $gitlabApiAttributes, 'endpoint' => '/projects/404'];

$groupedAttributes = $gitlabApiAttributes + ['group_name' => 'Acme, Platform'];

$gitlab['scenarios'][] = ['kind' => 'repositories', 'name' => 'repositories'] + p13Record(
    'repositories',
    [[
        'body' => json_encode([
            ['id' => 10, 'name' => 'app', 'path_with_namespace' => 'Acme/team/app', 'default_branch' => 'main', 'web_url' => 'https://gitlab.com/Acme/team/app', 'namespace' => ['full_path' => 'Acme/team', 'kind' => 'group']],
            ['id' => 11, 'name' => 'platform-tools', 'path_with_namespace' => 'platform/platform-tools', 'default_branch' => 'trunk', 'web_url' => 'https://gitlab.com/platform/platform-tools', 'namespace' => ['full_path' => 'platform', 'kind' => 'group']],
            ['id' => 12, 'name' => 'other', 'path_with_namespace' => 'someone/other', 'default_branch' => null, 'web_url' => 'https://gitlab.com/someone/other', 'namespace' => ['full_path' => 'someone', 'kind' => 'user']],
        ]),
        'headers' => p13Json(),
    ]],
    function () use ($groupedAttributes): array {
        return loadGitlabRepositories(p13Gitlab($groupedAttributes), 1);
    }
) + ['app' => $groupedAttributes, 'page' => 1];

$manyProjects = array_map(fn (int $i): array => [
    'id' => 1000 + $i,
    'name' => "project-{$i}",
    'path_with_namespace' => 'Acme/team/project-'.$i,
    'default_branch' => 'main',
    'web_url' => 'https://gitlab.com/Acme/team/project-'.$i,
    'namespace' => ['full_path' => 'Acme/team', 'kind' => 'group'],
], range(1, 100));

$gitlab['scenarios'][] = ['kind' => 'repositories', 'name' => 'repositories_has_more'] + p13Record(
    'repositories_has_more',
    [['body' => json_encode($manyProjects), 'headers' => p13Json()]],
    function () use ($groupedAttributes): array {
        return loadGitlabRepositories(p13Gitlab($groupedAttributes), 2);
    }
) + ['app' => $groupedAttributes, 'page' => 2];

$gitlab['scenarios'][] = ['kind' => 'repositories', 'name' => 'repositories_failure'] + p13Record(
    'repositories_failure',
    [
        ['body' => '{"message":"500 Internal Server Error"}', 'status' => 500, 'headers' => p13Json()],
        ['body' => '{"message":"500 Internal Server Error"}', 'status' => 500, 'headers' => p13Json()],
        ['body' => '{"message":"500 Internal Server Error"}', 'status' => 500, 'headers' => p13Json()],
    ],
    function () use ($groupedAttributes): array {
        return loadGitlabRepositories(p13Gitlab($groupedAttributes), 1);
    }
) + ['app' => $groupedAttributes, 'page' => 1];

$gitlab['scenarios'][] = ['kind' => 'branches', 'name' => 'branches'] + p13Record(
    'branches',
    [[
        'body' => json_encode([
            ['name' => 'main', 'default' => true, 'commit' => ['id' => 'aaa111']],
            ['name' => 'release/1.0', 'default' => false, 'commit' => ['id' => 'bbb222']],
        ]),
        'headers' => p13Json(),
    ]],
    function () use ($gitlabApiAttributes): array {
        return loadGitlabBranches(p13Gitlab($gitlabApiAttributes), 42, 1);
    }
) + ['app' => $gitlabApiAttributes, 'project_id' => 42, 'page' => 1];

$gitlab['scenarios'][] = ['kind' => 'branches', 'name' => 'branches_failure'] + p13Record(
    'branches_failure',
    [
        ['body' => '{"message":"500 Internal Server Error"}', 'status' => 500, 'headers' => p13Json()],
        ['body' => '{"message":"500 Internal Server Error"}', 'status' => 500, 'headers' => p13Json()],
        ['body' => '{"message":"500 Internal Server Error"}', 'status' => 500, 'headers' => p13Json()],
    ],
    function () use ($gitlabApiAttributes): array {
        return loadGitlabBranches(p13Gitlab($gitlabApiAttributes), 42, 1);
    }
) + ['app' => $gitlabApiAttributes, 'project_id' => 42, 'page' => 1];

// GitlabProvider::getUserByToken reads /api/v4/user with a Bearer token.
$history = [];
$mock = new MockHandler([new GuzzleResponse(200, ['Content-Type' => 'application/json'], json_encode([
    'id' => 501,
    'username' => 'alade',
    'name' => 'Alade C. Yessoufou',
    'email' => 'alade@example.com',
    'avatar_url' => 'https://gitlab.com/uploads/alade/avatar.png',
    'state' => 'active',
]))]);
$stack = HandlerStack::create($mock);
$stack->push(Middleware::history($history));

$provider = new GitlabProvider(HttpRequest::create('/auth/gitlab/callback', 'GET'), 'client-id', 'client-secret', 'https://coolify.example.com/auth/callback');
$provider->setHost('https://gitlab.com');
$provider->setHttpClient(new GuzzleClient(['handler' => $stack]));

$gitlabUser = $provider->userFromToken('gitlab-user-token')->getRaw();
$providerRequest = $history[0]['request'];

$gitlab['provider_user'] = [
    'host' => 'https://gitlab.com',
    'token' => 'gitlab-user-token',
    'exchanges' => [[
        'method' => $providerRequest->getMethod(),
        'url' => (string) $providerRequest->getUri(),
        'headers' => p13RequestHeaders($providerRequest->getHeaders()),
        'body' => (string) $providerRequest->getBody(),
        'status' => 200,
        'response_headers' => ['Content-Type' => 'application/json'],
        'response_body' => json_encode($gitlabUser),
    ]],
    'want' => $gitlabUser,
];

p13Write('gitlab_http.json', $gitlab);

// ---------------------------------------------------------------------------
// Gitea
// ---------------------------------------------------------------------------

$gitea = ['now' => $now->toIso8601ZuluString(), 'scenarios' => []];

function p13Gitea(array $attributes): P13GiteaApp
{
    $source = P13GiteaApp::make($attributes + ['team_id' => 1, 'is_public' => false]);
    $source->exists = true;

    return $source;
}

$giteaBase = [
    'name' => 'Acme Gitea',
    'html_url' => 'https://gitea.com',
    'api_url' => 'https://gitea.com',
    'client_id' => 'gitea-client-id',
    'client_secret' => 'gitea-client-secret',
    'redirect_uri' => 'https://coolify.example.com/auth/gitea/callback',
];

$giteaTokens = function (GiteaApp $source): array {
    $at = time();

    return [
        'access_token' => $source->access_token,
        'refresh_token' => $source->refresh_token,
        'expires_at' => (int) $source->expires_at,
        'expires_in' => (int) $source->expires_at - $at,
    ];
};

$giteaStale = $giteaBase + [
    'access_token' => 'expired-access',
    'refresh_token' => 'expired-refresh',
    'expires_at' => $now->timestamp - 86400,
];

$gitea['scenarios'][] = ['kind' => 'refresh', 'name' => 'refresh_fresh_token'] + p13Record(
    'refresh_fresh_token',
    [],
    function () use ($giteaBase, $giteaTokens, $now): array {
        $source = p13Gitea($giteaBase + ['access_token' => 'old-access', 'refresh_token' => 'old-refresh', 'expires_at' => $now->timestamp + 7200]);
        refreshGiteaToken($source);

        return $giteaTokens($source);
    }
) + ['app' => $giteaBase + ['access_token' => 'old-access', 'refresh_token' => 'old-refresh', 'expires_at' => $now->timestamp + 7200]];

$gitea['scenarios'][] = ['kind' => 'refresh', 'name' => 'refresh_expired_token'] + p13Record(
    'refresh_expired_token',
    [[
        'body' => '{"access_token":"new-access","refresh_token":"new-refresh","token_type":"bearer","expires_in":1800}',
        'headers' => p13Json(),
    ]],
    function () use ($giteaStale, $giteaTokens): array {
        $source = p13Gitea($giteaStale);
        refreshGiteaToken($source);

        return $giteaTokens($source);
    }
) + ['app' => $giteaStale];

$gitea['scenarios'][] = ['kind' => 'refresh', 'name' => 'refresh_keeps_refresh_token'] + p13Record(
    'refresh_keeps_refresh_token',
    [['body' => '{"access_token":"new-access","expires_in":1800}', 'headers' => p13Json()]],
    function () use ($giteaStale, $giteaTokens): array {
        $source = p13Gitea($giteaStale);
        refreshGiteaToken($source);

        return $giteaTokens($source);
    }
) + ['app' => $giteaStale];

$gitea['scenarios'][] = ['kind' => 'refresh', 'name' => 'refresh_default_expiry'] + p13Record(
    'refresh_default_expiry',
    [['body' => '{"access_token":"new-access","refresh_token":"new-refresh"}', 'headers' => p13Json()]],
    function () use ($giteaStale, $giteaTokens): array {
        $source = p13Gitea($giteaStale);
        refreshGiteaToken($source);

        return $giteaTokens($source);
    }
) + ['app' => $giteaStale];

$noExpiryGiteaAttributes = $giteaBase + [
    'access_token' => 'no-expiry-access',
    'refresh_token' => 'no-expiry-refresh',
    'expires_at' => null,
];

$gitea['scenarios'][] = ['kind' => 'refresh', 'name' => 'refresh_without_expiry_value'] + p13Record(
    'refresh_without_expiry_value',
    [[
        'body' => '{"access_token":"new-access","refresh_token":"new-refresh"}',
        'headers' => p13Json(),
    ]],
    function () use ($noExpiryGiteaAttributes, $giteaTokens): array {
        $source = p13Gitea($noExpiryGiteaAttributes);
        refreshGiteaToken($source);

        return $giteaTokens($source);
    }
) + ['app' => $noExpiryGiteaAttributes];

$gitea['scenarios'][] = ['kind' => 'refresh', 'name' => 'refresh_without_refresh_token'] + p13Record(
    'refresh_without_refresh_token',
    [],
    function () use ($giteaBase, $giteaTokens, $now): array {
        $source = p13Gitea($giteaBase + ['access_token' => 'expired-access', 'refresh_token' => null, 'expires_at' => $now->timestamp - 86400]);
        refreshGiteaToken($source);

        return $giteaTokens($source);
    }
) + ['app' => $giteaBase + ['access_token' => 'expired-access', 'refresh_token' => null, 'expires_at' => $now->timestamp - 86400]];

$gitea['scenarios'][] = ['kind' => 'refresh', 'name' => 'refresh_rejected'] + p13Record(
    'refresh_rejected',
    [[
        'body' => '{"error":"invalid_grant","error_description":"Refresh token is invalid"}',
        'status' => 400,
        'headers' => p13Json(),
    ]],
    function () use ($giteaStale, $giteaTokens): array {
        $source = p13Gitea($giteaStale);
        refreshGiteaToken($source);

        return $giteaTokens($source);
    }
) + ['app' => $giteaStale];

$giteaApiAttributes = $giteaBase + [
    'access_token' => 'api-access',
    'refresh_token' => 'api-refresh',
    'expires_at' => $now->timestamp + 7200,
];

$gitea['scenarios'][] = ['kind' => 'api', 'name' => 'api_get'] + p13Record(
    'api_get',
    [['body' => '[{"id":1,"login":"alade"}]', 'headers' => p13Json(['X-Total-Count' => '4'])]],
    function () use ($giteaApiAttributes): array {
        return giteaApi(p13Gitea($giteaApiAttributes), '/user');
    }
) + ['app' => $giteaApiAttributes, 'endpoint' => '/user'];

$gitea['scenarios'][] = ['kind' => 'api', 'name' => 'api_failure'] + p13Record(
    'api_failure',
    [
        ['body' => '{"message":"not found"}', 'status' => 404, 'headers' => p13Json()],
        ['body' => '{"message":"not found"}', 'status' => 404, 'headers' => p13Json()],
        ['body' => '{"message":"not found"}', 'status' => 404, 'headers' => p13Json()],
    ],
    function () use ($giteaApiAttributes): array {
        return giteaApi(p13Gitea($giteaApiAttributes), '/repos/acme/missing');
    }
) + ['app' => $giteaApiAttributes, 'endpoint' => '/repos/acme/missing'];

$filteredAttributes = $giteaApiAttributes + ['organization' => 'Acme'];

$giteaRepositories = [
    ['id' => 20, 'name' => 'app', 'full_name' => 'Acme/app', 'default_branch' => 'main', 'html_url' => 'https://gitea.com/Acme/app', 'owner' => ['login' => 'Acme']],
    ['id' => 21, 'name' => 'web', 'full_name' => 'acme/web', 'default_branch' => null, 'html_url' => 'https://gitea.com/acme/web', 'owner' => ['login' => 'acme']],
    ['id' => 22, 'name' => 'other', 'full_name' => 'someone/other', 'default_branch' => 'main', 'html_url' => 'https://gitea.com/someone/other', 'owner' => ['login' => 'someone']],
];

$gitea['scenarios'][] = ['kind' => 'repositories', 'name' => 'repositories'] + p13Record(
    'repositories',
    [['body' => json_encode($giteaRepositories), 'headers' => p13Json()]],
    function () use ($filteredAttributes): array {
        return loadGiteaRepositories(p13Gitea($filteredAttributes), 1);
    }
) + ['app' => $filteredAttributes, 'page' => 1];

$manyGiteaRepositories = array_map(fn (int $i): array => [
    'id' => 2000 + $i,
    'name' => "repo-{$i}",
    'full_name' => "Acme/repo-{$i}",
    'default_branch' => 'main',
    'html_url' => "https://gitea.com/Acme/repo-{$i}",
    'owner' => ['login' => $i === 50 ? 'someone' : 'Acme'],
], range(1, 50));

$gitea['scenarios'][] = ['kind' => 'repositories', 'name' => 'repositories_has_more'] + p13Record(
    'repositories_has_more',
    [['body' => json_encode($manyGiteaRepositories), 'headers' => p13Json()]],
    function () use ($filteredAttributes): array {
        return loadGiteaRepositories(p13Gitea($filteredAttributes), 2);
    }
) + ['app' => $filteredAttributes, 'page' => 2];

$giteaBranches = [
    ['name' => 'main', 'commit' => ['id' => 'ccc333'], 'protected' => true],
    ['name' => 'develop', 'commit' => ['id' => 'ddd444'], 'protected' => false],
];

$gitea['scenarios'][] = ['kind' => 'branches', 'name' => 'branches'] + p13Record(
    'branches',
    [['body' => json_encode($giteaBranches), 'headers' => p13Json()]],
    function () use ($giteaApiAttributes): array {
        return loadGiteaBranches(p13Gitea($giteaApiAttributes), 'acme/app', 1);
    }
) + ['app' => $giteaApiAttributes, 'full_name' => 'acme/app', 'page' => 1];

$gitea['scenarios'][] = ['kind' => 'branches', 'name' => 'branches_encodes_full_name'] + p13Record(
    'branches_encodes_full_name',
    [['body' => json_encode($giteaBranches), 'headers' => p13Json()]],
    function () use ($giteaApiAttributes): array {
        return loadGiteaBranches(p13Gitea($giteaApiAttributes), 'acme/my app', 3);
    }
) + ['app' => $giteaApiAttributes, 'full_name' => 'acme/my app', 'page' => 3];

$gitea['scenarios'][] = ['kind' => 'branches', 'name' => 'branches_failure'] + p13Record(
    'branches_failure',
    [
        ['body' => '{"message":"internal error"}', 'status' => 500, 'headers' => p13Json()],
        ['body' => '{"message":"internal error"}', 'status' => 500, 'headers' => p13Json()],
        ['body' => '{"message":"internal error"}', 'status' => 500, 'headers' => p13Json()],
    ],
    function () use ($giteaApiAttributes): array {
        return loadGiteaBranches(p13Gitea($giteaApiAttributes), 'acme/app', 1);
    }
) + ['app' => $giteaApiAttributes, 'full_name' => 'acme/app', 'page' => 1];

p13Write('gitea_http.json', $gitea);

fwrite(STDERR, "done\n");
