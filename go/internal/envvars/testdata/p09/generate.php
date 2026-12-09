<?php

/**
 * Records the PHP behavior of the environment-variable helpers for the Go package
 * internal/envvars (task P-09). The gate is the parser fixture
 * tests/Fixtures/parser/service-reference.yaml: this script reads it and records what the
 * PHP helpers say about every environment entry in it.
 *
 * Run from the repository root:
 *   COOLIFY_PHP_AUTOLOAD=/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php \
 *     php go/internal/envvars/testdata/p09/generate.php > go/internal/envvars/testdata/p09/cases.json
 *
 * The script reads PHP code, it does not run the PHP app.
 */

use App\Support\RemoteSecretReferences;
use Lcobucci\JWT\Encoding\ChainedFormatter;
use Lcobucci\JWT\Encoding\JoseEncoder;
use Lcobucci\JWT\Signer\Hmac\Sha256;
use Lcobucci\JWT\Signer\Key\InMemory;
use Lcobucci\JWT\Token\Builder;

$autoload = getenv('COOLIFY_PHP_AUTOLOAD') ?: '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';
require $autoload;

$root = dirname(__DIR__, 5);
$compose = file_get_contents($root.'/tests/Fixtures/parser/service-reference.yaml');

$shape = function (string $value): array {
    $decoded = base64_decode($value, true);

    return [
        'length' => strlen($value),
        'alnum' => preg_match('/^[A-Za-z0-9]+$/', $value) === 1,
        'lower_alnum' => preg_match('/^[a-z0-9]+$/', $value) === 1,
        'hex' => preg_match('/^[0-9a-f]+$/', $value) === 1,
        'base64' => $decoded !== false && base64_encode($decoded) === $value,
    ];
};

$envText = <<<'ENV'
# a comment line
EMPTY_LINE_FOLLOWS

PLAIN=value
TRAILING=value   # why this is set
HASH_IN_WORD=abc#def
DOUBLE_QUOTED="a # b"  # after quotes
SINGLE_QUOTED='kept # here'
NO_CLOSING="unterminated
EDGE_SPACES=  padded value
EQUALS=a=b=c
EMPTY_VALUE=
DOTTED.KEY=dotted
EMPTY_COMMENT=value   #
QUOTED_NO_COMMENT="plain"
SINGLE_WITH_EQUALS='x=y'
DUP_FIRST=one
AFTER_DUP=x
DUP_FIRST=two
ENV;

$devText = <<<'ENV'
# coolify: literal
LITERAL=true
# coolify: buildtime=false runtime=false
PLAIN=value
QUOTED="a # b"  # the comment
NEGATIVE=-1
ENV;

$devErrors = [
    ['name' => 'directive without a key below it', 'text' => "# coolify: literal\n\nKEY=value\n"],
    ['name' => 'directive at the end', 'text' => "KEY=value\n# coolify: literal\n"],
    ['name' => 'unknown flag', 'text' => "# coolify: nope\nKEY=value\n"],
    ['name' => 'flag without a value name', 'text' => "# coolify: literal=maybe\nKEY=value\n"],
    ['name' => 'directive without flags', 'text' => "# coolify:\nKEY=value\n"],
];

$devErrorsOut = [];
foreach ($devErrors as $case) {
    try {
        parseEnvDevView($case['text'], ['literal' => false, 'buildtime' => true, 'runtime' => true]);
        $devErrorsOut[] = ['name' => $case['name'], 'text' => $case['text'], 'error' => null];
    } catch (InvalidArgumentException $e) {
        $devErrorsOut[] = ['name' => $case['name'], 'text' => $case['text'], 'error' => $e->getMessage()];
    }
}

$magicKeys = [
    'SERVICE_PASSWORD_WEB',
    'SERVICE_PASSWORD_64_WEB',
    'SERVICE_PASSWORDWITHSYMBOLS_WEB',
    'SERVICE_PASSWORDWITHSYMBOLS_64_WEB',
    'SERVICE_BASE64_WEB',
    'SERVICE_BASE64_32_WEB',
    'SERVICE_BASE64_64_WEB',
    'SERVICE_BASE64_128_WEB',
    'SERVICE_REALBASE64_WEB',
    'SERVICE_REALBASE64_32_WEB',
    'SERVICE_REALBASE64_64_WEB',
    'SERVICE_REALBASE64_128_WEB',
    'SERVICE_HEX_32_WEB',
    'SERVICE_HEX_64_WEB',
    'SERVICE_HEX_128_WEB',
    'SERVICE_USER_WEB',
    'SERVICE_LOWERCASEUSER_WEB',
    'SERVICE_SUPABASEANON_KEY',
    'SERVICE_SUPABASESERVICE_KEY',
    'SERVICE_URL_WEB',
    'SERVICE_URL_WEB_8080',
    'SERVICE_FQDN_MY_APP',
    'SERVICE_FQDN_MY_APP_80',
    'SERVICE_FQDN_BLOG_2368',
    'SERVICE_FOO_WEB',
    'SERVICE_NAME_WEB',
    'PLAIN_KEY',
];

$magic = [];
foreach ($magicKeys as $key) {
    $parsed = parseEnvVariable($key);
    $magic[$key] = [
        'command' => $parsed['command'] === null ? null : (string) $parsed['command'],
        'for_service' => $parsed['forService'] === null ? null : (string) $parsed['forService'],
        'port' => $parsed['port'] === null ? null : (string) $parsed['port'],
        'command_short' => (string) parseCommandFromMagicEnvVariable($key),
    ];
}

$generated = [];
$commands = [
    'PASSWORD', 'PASSWORD_64', 'PASSWORDWITHSYMBOLS', 'PASSWORDWITHSYMBOLS_64',
    'BASE64', 'BASE64_32', 'BASE64_64', 'BASE64_128',
    'REALBASE64', 'REALBASE64_32', 'REALBASE64_64', 'REALBASE64_128',
    'HEX_32', 'HEX_64', 'HEX_128', 'USER', 'LOWERCASEUSER',
];
foreach ($commands as $command) {
    $value = generateEnvValue($command);
    $generated[$command] = $value === null ? null : $shape($value);
}
$generated['UNKNOWN'] = generateEnvValue('FOO');

$supabaseKey = 'p09supabasesigningkey000000000000';
$supabase = [];
foreach (['anon' => 'SUPABASEANON', 'service_role' => 'SUPABASESERVICE'] as $role => $command) {
    $key = InMemory::plainText($supabaseKey);
    $now = Carbon\CarbonImmutable::createFromFormat('Y-m-d H:i:s', '2026-12-08 10:30:00', 'UTC');
    $now = $now->setTime((int) $now->format('H'), (int) $now->format('i'));
    $token = (new Builder(new JoseEncoder, ChainedFormatter::default()))
        ->issuedBy('supabase')
        ->issuedAt($now)
        ->expiresAt($now->modify('+100 year'))
        ->withClaim('role', $role)
        ->getToken(new Sha256, $key);

    $supabase[$command] = [
        'role' => $role,
        'issued_at' => $now->getTimestamp(),
        'expires_at' => $now->modify('+100 year')->getTimestamp(),
        'token' => $token->toString(),
    ];
}

$secretValues = [
    'contains' => [
        '{{vault.API_KEY}}',
        'prefix-{{ vault.DB_PASSWORD }}-suffix',
        '{{vault.}}',
        '{{secret.API_KEY}}',
        '{{vault.KEY_WITH_DOTS.NAME}}',
        'plain',
        '',
    ],
    'substitute' => [
        ['value' => '{{vault.A}}-{{vault.B}}', 'secrets' => ['A' => 'one', 'B' => 'two']],
        ['value' => '{{vault.A}}-{{vault.MISSING}}', 'secrets' => ['A' => 'one']],
        ['value' => 'x{{vault.A}}y{{vault.A}}', 'secrets' => ['A' => '!']],
    ],
];

$sharedScans = [
    '{{team.DATABASE_PASSWORD}}',
    'prefix {{ project.API_KEY }} suffix',
    '{{environment.SHARED_KEY}} {{environment.SHARED_KEY}}',
    '{{server.VAR_WITH.DOT}}',
    '{{unknown.TYPE}}',
    'nothing here',
];

$shared = [];
foreach ($sharedScans as $value) {
    preg_match_all(SHARED_VARIABLE_REFERENCE_PATTERN, $value, $matches, PREG_SET_ORDER);
    $shared[$value] = array_map(
        fn (array $match): array => ['text' => $match[0], 'type' => $match[1], 'key' => $match[2]],
        $matches,
    );
}

$commentsCompose = <<<'YAML'
services:
  map-service:
    environment:
      PLAIN_VALUE: plain  # first comment
      QUOTED_VALUE: "a # b"  # quoted comment
      EMPTY_VALUE:  # empty value comment
      NO_COMMENT: value#not-a-comment
      MAP_NULL:
    ports:
      - "80:80"
  list-service:
    image: nginx
    environment:
      - LIST_VALUE=one  # list comment
      - LIST_BARE  # bare comment
      - LIST_NO_COMMENT=two
      - LIST_EMPTY=  # empty list comment
      - LIST_HASH=x #hash-inside
  inline-service:
    environment: {INLINE_KEY: value}
    image: nginx
YAML;

$referencesCompose = <<<'YAML'
services:
  one:
    environment:
      - FOO=$FOO
      - BAR=${BAR:-one-default}
      - BAR_BARE=${BAR}
      - REQ=${REQ:?REQ required}
      - NEST=${NEST:-${NEST_INNER:-nested}}
      - DASH=${DASH-single-dash}
      - SELF=${SELF}
      - ESCAPED=$$ESCAPED
  two:
    environment:
      - FOO_DEFAULT=${FOO:-the-default}
      - BAR_DEFAULT=${BAR:-second}
      - REQ_BARE=$REQ
      - SELF_REF=$SELF
YAML;

$composeSources = [
    'parser' => $compose,
    'comments' => $commentsCompose,
    'references' => $referencesCompose,
];

$composeOut = [];
foreach ($composeSources as $name => $raw) {
    $hardcoded = [];
    foreach (extractHardcodedEnvironmentVariables($raw) as $assignment) {
        $hardcoded[] = [
            'service' => $assignment['service_name'],
            'key' => $assignment['key'],
            'value' => $assignment['value'],
            'comment' => $assignment['comment'],
            'passthrough' => $assignment['is_passthrough'],
        ];
    }

    $keys = array_values(array_unique(array_column($hardcoded, 'key')));
    $info = [];
    $required = [];
    $bareDefault = [];
    $shouldUnset = [];
    foreach ($keys as $key) {
        $info[$key] = dockerComposeEnvironmentVariableInfo($raw, $key);
        $required[$key] = dockerComposeEnvironmentVariableIsRequired($raw, $key);
        $bareDefault[$key] = dockerComposeBareReferenceDefault($raw, $key);
        $shouldUnset[$key] = dockerComposeEnvironmentVariableShouldBeUnset($raw, $key, null);
    }

    $composeOut[$name] = [
        'yaml_comments' => extractYamlEnvironmentComments($raw),
        'hardcoded' => $hardcoded,
        'info' => $info,
        'required' => $required,
        'bare_default' => $bareDefault,
        'should_unset' => $shouldUnset,
        'legacy_keys' => dockerComposeVariablesWithStoredValueBeforeExactEscaping($raw)->values()->all(),
    ];
}

$out = [
    'env_file' => [
        'input' => $envText,
        'expected' => parseEnvFormatToArray($envText),
        'order' => array_keys(parseEnvFormatToArray($envText)),
    ],
    'dev_view' => [
        'values' => array_map(
            fn (string $value): array => ['value' => $value, 'formatted' => formatEnvValueForDevView($value)],
            ['plain', ' padded ', "two\nlines", '"quoted start', "'single start", 'has # hash', 'has both \' and "', ''],
        ),
        'text' => $devText,
        'flags' => ['literal' => false, 'buildtime' => true, 'runtime' => true],
        'parsed' => parseEnvDevView($devText, ['literal' => false, 'buildtime' => true, 'runtime' => true]),
        'errors' => $devErrorsOut,
    ],
    'magic' => $magic,
    'generated' => $generated,
    'supabase' => ['key' => $supabaseKey, 'tokens' => $supabase],
    'remote_secrets' => [
        'contains' => array_combine(
            $secretValues['contains'],
            array_map(fn (string $value): bool => RemoteSecretReferences::containsReference($value), $secretValues['contains']),
        ),
        'keys' => array_combine(
            $secretValues['contains'],
            array_map(fn (string $value): array => RemoteSecretReferences::referencedKeys($value), $secretValues['contains']),
        ),
        'substitute' => array_map(fn (array $case): array => [
            'value' => $case['value'],
            'secrets' => $case['secrets'],
            'result' => RemoteSecretReferences::substitute($case['value'], $case['secrets']),
            'missing' => RemoteSecretReferences::missingKeys($case['value'], $case['secrets']),
        ], $secretValues['substitute']),
    ],
    'shared' => $shared,
    'compose' => $composeOut,
    'compose_sources' => $composeSources,
];

echo json_encode($out, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE), "\n";
