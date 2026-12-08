<?php

/**
 * Generates fixtures.json from the PHP implementation of the Docker helpers.
 *
 * Run from the repository root:
 *   php go/internal/docker/testdata/gen_fixtures.php
 *
 * Requires the PHP app's vendor directory (the port reads the same source base).
 * Set COOLIFY_PHP_AUTOLOAD (or COOLIFY_VENDOR) to another checkout when needed.
 */

declare(strict_types=1);

error_reporting(E_ALL & ~E_DEPRECATED & ~E_USER_DEPRECATED);

require getenv('COOLIFY_PHP_AUTOLOAD')
    ?: getenv('COOLIFY_VENDOR')
    ?: '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';

use App\Models\Application;
use App\Models\ApplicationSetting;
use App\Models\Server;
use App\Models\ServerSetting;
use App\Services\DockerImageParser;
use App\Services\DockerRegistryLogins;
use Carbon\Carbon;
use Illuminate\Config\Repository;
use Illuminate\Container\Container;
use Illuminate\Foundation\Application as Laravel;

// dockerStopCommand() and checkMinimumDockerEngineVersion() read config().
$app = new Laravel(dirname(__DIR__, 5));
$app->instance('config', new Repository([
    'app' => ['env' => 'production'],
    'constants' => [
        'coolify' => ['version' => '4.6.0'],
        'docker' => ['minimum_required_version' => '24.0', 'stop_timeout_flag_version' => '28.0.0'],
    ],
]));
Container::setInstance($app);

$dir = __DIR__;
$fixtures = [];

/** PHP encodes an empty associative array as [], which Go decodes into a nil map. */
function p03Map(array $value): object
{
    return (object) $value;
}

function p03Unique(array $values): array
{
    return array_values(array_unique($values));
}

function p03Server(bool $swarm = false, string $user = 'root'): Server
{
    $server = new Server(['user' => $user]);
    $server->setRelation('settings', new ServerSetting([
        'is_swarm_manager' => $swarm,
        'is_swarm_worker' => false,
    ]));

    return $server;
}

// --- DockerImageParser -----------------------------------------------------

$imageInputs = [
    'nginx',
    'nginx:1.25',
    'docker.io/library/nginx:1.25',
    'ghcr.io/org/app:v1',
    'registry:5000/app',
    'registry:5000/app:tag',
    'nginx@sha256:'.str_repeat('a', 64),
    'nginx:'.str_repeat('B', 64),
    'app@sha256:short',
    '',
    'ubuntu',
    'quay.io/foo/bar@sha256:'.str_repeat('0', 64),
    'localhost:5000/foo',
    'foo/bar',
    'a:b/c',
    ':latest',
    'registry:5000',
];

$fixtures['parse_image'] = [];
foreach ($imageInputs as $input) {
    $image = (new DockerImageParser)->parse($input);
    $fixtures['parse_image'][] = [
        'input' => $input,
        'want' => [
            'registry' => $image->getRegistryUrl(),
            'name' => $image->getImageName(),
            'tag' => $image->getTag(),
            'hash' => $image->isImageHash(),
            'full_with_hash' => $image->getFullImageNameWithHash(),
            'full_without_tag' => $image->getFullImageNameWithoutTag(),
        ],
    ];
}

// --- DockerRegistryLogins --------------------------------------------------

$fixtures['registry_normalize'] = [];
foreach ([
    'https://index.docker.io/v1/',
    'http://registry.example.com:5000/path',
    'INDEX.DOCKER.IO',
    'registry-1.docker.io',
    'registry.hub.docker.com',
    'docker.io',
    'ghcr.io',
    '  Ghcr.IO  ',
    '',
    'https://',
    'localhost:5000',
    'user@registry.example.com',
    'HTTPS://Example.COM/Deep/Path',
] as $input) {
    $fixtures['registry_normalize'][] = ['input' => $input, 'want' => DockerRegistryLogins::normalizeRegistry($input)];
}

$fixtures['registry_from_image'] = [];
foreach ([
    'nginx',
    'nginx:1.25',
    'docker.io/library/nginx',
    'ghcr.io/org/app:tag',
    'localhost/app',
    'localhost:5000/app',
    'org/app',
    '',
    '  quay.io/a/b  ',
    'index.docker.io/library/x',
    'registry:5000/app',
    'sub.domain/org/app',
] as $input) {
    $fixtures['registry_from_image'][] = ['input' => $input, 'want' => DockerRegistryLogins::registryFromImage($input)];
}

$configInputs = [
    null,
    '',
    'not json',
    '[]',
    '{}',
    '{"auths":{"https://index.docker.io/v1/":{"auth":"dXNlcjpwYXNz"},"ghcr.io":{"username":"u","password":"p"},"bad key":{"auth":"x"}}}',
    '{"auths":{"ghcr.io":{"auth":"dXNlcjpwYXNz"}},"credHelpers":{"registry.example.com":"secretservice"},"credsStore":"desktop"}',
    '{"auths":{"ghcr.io":null,"quay.io":{"auth":"bm9jb2xvbg=="}}}',
    '{"auths":{"GHCR.IO":{"username":"UPPER"}}}',
    '{"auths":{"a.example.com":{"username":"only-user"}}}',
    '{"auths":{"b.example.com":{"auth":"!!!!"}}}',
    '{"auths":{"c.example.com":{"auth":"bm9jb2xvbg=="}}}',
    '{"auths":{"d.example.com":{"username":"has:colon","password":"p"}}}',
    '{"auths":{"e.example.com":{"username":"user","password":""}}}',
    '{"auths":{"f.example.com":{"username":"user","password":"p"}},"credHelpers":{"f.example.com":"helper"}}',
    '{"credHelpers":{"z.example.com":"helper","a.example.com":"helper2"}}',
    '{"auths":{"[2a01:4f8::1]:5000":{"auth":"dTpw"}}}',
];

$fixtures['registry_parse_config'] = [];
foreach ($configInputs as $config) {
    $registries = DockerRegistryLogins::parseConfig($config);
    $want = [];
    foreach ($registries as $registry => $entry) {
        $want[] = [
            'registry' => $registry,
            'source' => $entry['source'],
            'username' => $entry['username'],
        ];
    }
    $fixtures['registry_parse_config'][] = ['config' => $config, 'want' => $want];
}

$fixtures['registry_single_config'] = [];
foreach ([
    [null, 'ghcr.io'],
    ['not json', 'ghcr.io'],
    ['{}', 'ghcr.io'],
    ['{"auths":{"https://index.docker.io/v1/":{"auth":"dXNlcjpwYXNz"}}}', 'docker.io'],
    ['{"auths":{"https://index.docker.io/v1/":{"auth":"dXNlcjpwYXNz"}}}', 'index.docker.io'],
    ['{"auths":{"ghcr.io":{"username":"u","password":"p"}}}', 'GHCR.IO'],
    ['{"auths":{"ghcr.io":{"username":"u","password":"p"}}}', 'quay.io'],
    ['{"auths":{"ghcr.io":{"auth":"dXNlcjpwYXNz"}},"credsStore":"desktop"}', 'ghcr.io'],
    ['{"auths":{"ghcr.io":{"auth":"dXNlcjpwYXNz"}},"credHelpers":{"ghcr.io":"helper"}}', 'ghcr.io'],
    ['{"auths":{"ghcr.io":{"auth":"!!!!"}}}', 'ghcr.io'],
    ['{"auths":{"ghcr.io":{"auth":"bm9jb2xvbg=="}}}', 'ghcr.io'],
] as [$config, $registry]) {
    $result = DockerRegistryLogins::singleRegistryConfig($config, $registry);
    $fixtures['registry_single_config'][] = [
        'config' => $config,
        'registry' => $registry,
        'want' => ['status' => $result['status'], 'config' => $result['config']],
    ];
}

// --- Docker engine versions ------------------------------------------------

$fixtures['parse_engine_version'] = [];
foreach ([
    null,
    '',
    '   ',
    '27.1.2',
    'Docker version 27.1.2, build abc',
    '27',
    'v27.1',
    'garbage',
    '1.2.3.4',
    ' 28.0 ',
    '0.0.0',
    'Docker version 28.0.0-rc.1',
] as $input) {
    $fixtures['parse_engine_version'][] = ['input' => $input, 'want' => parseDockerEngineVersion($input)];
}

$fixtures['engine_version_from_json'] = [];
foreach ([
    null,
    '',
    '  ',
    'not json',
    '{}',
    '[]',
    '{"Server":{"Version":"27.1.2"}}',
    '{"Server":{"Version":null}}',
    '{"Server":{"Version":27}}',
    '{"Server":{"Version":"28.0.0-beta"}}',
] as $input) {
    $fixtures['engine_version_from_json'][] = ['input' => $input, 'want' => dockerEngineVersionFromJson($input)];
}

$fixtures['stop_timeout_option'] = [];
foreach ([null, '', '27.1', '28.0.0', '28.0', '29.1.2', '28.0.0-beta', 'garbage', '27.10.0'] as $input) {
    $fixtures['stop_timeout_option'][] = ['input' => $input, 'want' => dockerStopTimeoutOption($input)];
}

$fixtures['check_minimum_version'] = [];
foreach ([
    ['23.0.1', '24.0'],
    ['24.0', '24.0'],
    ['27.1', '24.0'],
    ['', '24.0'],
    ['garbage', '24.0'],
    ['30.1.2', '24.0'],
] as [$version, $minimum]) {
    $fixtures['check_minimum_version'][] = [
        'version' => $version,
        'minimum' => $minimum,
        'want' => checkMinimumDockerEngineVersion($version),
    ];
}

// --- Docker commands -------------------------------------------------------

$fixtures['escape_shell_value'] = [];
foreach (['abc', '', "a'b", 'a b', 'a"b', 'a$b', "a\nb", 'é', 'a;rm -rf /'] as $input) {
    $fixtures['escape_shell_value'][] = ['input' => $input, 'want' => escapeShellValue($input)];
}

$fixtures['docker_stop_command'] = [];
foreach ([
    [10, 'abc', null],
    [10, 'abc', '27.1'],
    [30, "'a' 'b'", '28.1.0'],
    [0, 'x', 'garbage'],
] as [$timeout, $containers, $version]) {
    $fixtures['docker_stop_command'][] = [
        'timeout' => $timeout,
        'containers' => $containers,
        'version' => $version,
        'want' => dockerStopCommand($timeout, $containers, $version),
    ];
}

$fixtures['docker_remove_with_timeout'] = [];
foreach ([
    ['abc', 60, 10],
    ["a'b", 30, 5],
    ['', 1, 1],
] as [$container, $timeout, $killAfter]) {
    $fixtures['docker_remove_with_timeout'][] = [
        'container' => $container,
        'timeout' => $timeout,
        'killAfter' => $killAfter,
        'want' => dockerRemoveCommandWithTimeout($container, $timeout, $killAfter),
    ];
}

$fixtures['docker_remove_command'] = [];
foreach (['abc', "a'b", ''] as $container) {
    $fixtures['docker_remove_command'][] = ['container' => $container, 'want' => dockerRemoveCommand($container)];
}

$fixtures['docker_ignore_error'] = [];
foreach ([
    ['docker rm -f abc', 'No such container:'],
    ['docker network rm net', 'network .* not found'],
    ["echo 'hi'", "a'b"],
] as [$command, $pattern]) {
    $fixtures['docker_ignore_error'][] = [
        'command' => $command,
        'ignoredError' => $pattern,
        'want' => dockerCommandIgnoringError($command, $pattern),
    ];
}

$fixtures['docker_network_remove'] = [];
foreach (['net', "a'b", ''] as $network) {
    $fixtures['docker_network_remove'][] = ['network' => $network, 'want' => dockerNetworkRemoveCommand($network)];
}

$fixtures['docker_readonly_mount'] = [];
foreach ([
    ['/host/config.yml', '/app/config.yml'],
    ["/a b/x'y", '/target'],
] as [$source, $target]) {
    $fixtures['docker_readonly_mount'][] = [
        'source' => $source,
        'target' => $target,
        'want' => dockerReadOnlyFileMountOption($source, $target),
    ];
}

$fixtures['compose_project_mounts'] = [];
foreach (['proj', "a'b", ''] as $project) {
    $fixtures['compose_project_mounts'][] = ['project' => $project, 'want' => composeProjectMountsCommand($project)];
}

$fixtures['execute_in_docker'] = [];
foreach ([
    ['abc', 'echo hi'],
    ['abc', "echo 'hi'"],
    ['', "a'b"],
] as [$container, $command]) {
    $fixtures['execute_in_docker'][] = [
        'container' => $container,
        'command' => $command,
        'want' => executeInDocker($container, $command),
    ];
}

$fixtures['docker_config_prefix'] = [];
foreach ([[false], [true]] as [$nonRoot]) {
    $fixtures['docker_config_prefix'][] = [
        'nonRoot' => $nonRoot,
        'want' => serverDockerConfigPrefix(p03Server(user: $nonRoot ? 'ubuntu' : 'root')),
    ];
}

$fixtures['build_container_status_command'] = [];
foreach ([
    [false, 'abc'],
    [true, 'web'],
    [false, "a'b"],
] as [$swarm, $container]) {
    $fixtures['build_container_status_command'][] = [
        'swarm' => $swarm,
        'container' => $container,
        'want' => buildContainerStatusCommand(p03Server($swarm), $container),
    ];
}

$fixtures['container_logs_command'] = [];
foreach ([
    [false, 'abc', 100, false],
    [true, 'abc', 50, true],
    [false, "a'b", 'all', false],
    [false, 'abc', 0, false],
] as [$swarm, $container, $lines, $timestamps]) {
    $fixtures['container_logs_command'][] = [
        'swarm' => $swarm,
        'container' => $container,
        'lines' => $lines,
        'timestamps' => $timestamps,
        'want' => buildContainerLogsCommand(p03Server($swarm), $container, $lines, $timestamps),
    ];
}

$fixtures['normalize_log_lines'] = [];
foreach (['all', 'all', -1, '-1', 0, 100, 10001, '5000', 'abc', null, true, false, 1.5, 2.0, ' 7 ', '+7', '-2', '', '0', '-1abc'] as $index => $input) {
    $fixtures['normalize_log_lines'][] = [
        'label' => (string) $index,
        'input' => $input,
        'want' => normalizeLogLines($input),
    ];
}

$fixtures['parse_log_timestamp'] = [];
foreach ([null, true, false, 1, 0, 2, '1', '0', 'true', 'TRUE', 'True', 'false', 'on', 'off', 'yes', 'no', '', 'maybe', ' true ', 'y', 'n'] as $index => $input) {
    $fixtures['parse_log_timestamp'][] = [
        'label' => (string) $index,
        'input' => $input,
        'want' => parseLogTimestampFlag($input),
    ];
}

// --- Escaping helpers ------------------------------------------------------

$fixtures['escape_env_variables'] = [];
foreach (['abc', '', "a\\b", "a\rb", "a\tb", "a\x0b", 'a"b', "a'b"] as $input) {
    $fixtures['escape_env_variables'][] = ['input' => $input, 'want' => escapeEnvVariables($input)];
}

$fixtures['escape_dollar_sign'] = [];
foreach (['abc', '', '$HOME', 'a$$b', '${X}'] as $input) {
    $fixtures['escape_dollar_sign'][] = ['input' => $input, 'want' => escapeDollarSign($input)];
}

$fixtures['escape_bash_env'] = [];
foreach ([null, '', 'abc', "a'b", 'a b', "a\nb"] as $input) {
    $fixtures['escape_bash_env'][] = ['input' => $input, 'want' => escapeBashEnvValue($input)];
}

$fixtures['escape_compose_env_file'] = [];
foreach ([null, '', 'abc', 'a"b', 'a\\b', '$VAR', '${VAR}', "a'b"] as $input) {
    foreach ([false, true] as $allow) {
        $fixtures['escape_compose_env_file'][] = [
            'input' => $input,
            'allowInterpolation' => $allow,
            'want' => escapeComposeEnvFileValue($input, $allow),
        ];
    }
}

$fixtures['escape_bash_double'] = [];
foreach ([null, '', 'abc', 'a"b', 'a\\b', '$VAR', '${VAR}', '$1', '$$', '$&', '`cmd`', 'path\\to\\file', '\\$HOME', "a$'b", 'a$%b', 'a$(id)'] as $input) {
    $fixtures['escape_bash_double'][] = ['input' => $input, 'want' => escapeBashDoubleQuoted($input)];
}

// --- Compose / build command injection -------------------------------------

$fixtures['inject_compose_flags'] = [];
foreach ([
    ['docker compose build', './cid/docker-compose.yml', '.env'],
    ['docker compose -f x build', './cid/docker-compose.yml', '.env'],
    ['docker compose --file=x up', './cid/docker-compose.yml', '.env'],
    ['docker compose -fx up', './cid/docker-compose.yml', '.env'],
    ['docker compose --env-file=.env up', './cid/docker-compose.yml', '.env'],
    ['echo docker compose build', './cid/docker-compose.yml', '.env'],
    ['docker  compose build', './cid/docker-compose.yml', '.env'],
    ['docker-compose up', './cid/docker-compose.yml', '.env'],
    ['docker compose -fromx build', './cid/docker-compose.yml', '.env'],
] as [$command, $composePath, $envPath]) {
    $fixtures['inject_compose_flags'][] = [
        'command' => $command,
        'composePath' => $composePath,
        'envPath' => $envPath,
        'want' => injectDockerComposeFlags($command, $composePath, $envPath),
    ];
}

$fixtures['inject_build_args'] = [];
foreach ([
    ['docker compose build', '--build-arg A --build-arg B'],
    ['docker compose -f f.yml build --no-cache', '--build-arg A'],
    ['docker buildx build --platform linux/amd64', '--build-arg A'],
    ['docker builder build', '--build-arg A'],
    ['docker compose push', '--build-arg A'],
    ['docker build', '--build-arg A'],
    ['docker compose build && docker compose push', '--build-arg A'],
    ['', '--build-arg A'],
    ['docker compose build', ''],
    ['docker compose build', '0'],
    ['docker compose buildx build', '--build-arg A'],
] as [$command, $args]) {
    $fixtures['inject_build_args'][] = [
        'command' => $command,
        'buildArgs' => $args,
        'want' => injectDockerComposeBuildArgs($command, $args),
    ];
}

$fixtures['railpack_builder_locked'] = [];
foreach (['docker compose build', "a'b && c"] as $command) {
    $fixtures['railpack_builder_locked'][] = ['command' => $command, 'want' => railpackBuilderLockedScript($command)];
}

$fixtures['railpack_builder_bootstrap'] = [['want' => railpackBuilderBootstrapScript()]];
$fixtures['railpack_builder_prune'] = [['want' => railpackBuilderPruneScript()]];

$fixtures['railpack_buildx_volume'] = [];
foreach ([[false, false], [true, true], [true, false], [false, true]] as [$isDev, $isLocalhost]) {
    $server = new Server();
    $server->forceFill(['id' => $isLocalhost ? 0 : 1, 'ip' => $isLocalhost ? 'host.docker.internal' : '1.2.3.4']);
    // railpackBuildxMetadataVolume() reads isDev() from config and isLocalhost() from the model.
    $app['config']->set('app.env', $isDev ? 'local' : 'production');
    $fixtures['railpack_buildx_volume'][] = [
        'isDev' => $isDev,
        'isLocalhost' => $isLocalhost,
        'want' => railpackBuildxMetadataVolume($server),
    ];
}
$app['config']->set('app.env', 'production');

$fixtures['railpack_builder_helper'] = [];
foreach ([
    ['$HOME/.docker/buildx', 'helper:1', 'docker build'],
    ['coolify-buildx', 'helper:2', "a'b"],
] as [$volume, $image, $command]) {
    $fixtures['railpack_builder_helper'][] = [
        'volume' => $volume,
        'image' => $image,
        'command' => $command,
        'want' => railpackBuilderHelperCommand($volume, $image, $command),
    ];
}

// --- Docker output parsing -------------------------------------------------

$fixtures['parse_container_json'] = [];
foreach ([
    '',
    "\n",
    "   \n",
    '{"ID":"a"}',
    "{\"ID\":\"a\"}\n{\"ID\":\"b\"}",
    '0',
    "{\"a\":1}\nnot json",
    "{\"Name\":\"x\",\"Ports\":[{\"PublicPort\":80}]}",
] as $input) {
    $fixtures['parse_container_json'][] = [
        'input' => $input,
        'want' => format_docker_command_output_to_json($input)->values()->all(),
    ];
}

$fixtures['parse_labels'] = [];
foreach ([
    'a=b,c=d',
    "a=b\nc=d",
    'a',
    'a=b=c',
    '=v',
    'a=b,',
    'a=b, c=d',
    'coolify.name=my app,coolify.managed=true',
] as $input) {
    $labels = format_docker_labels_to_json($input);
    $fixtures['parse_labels'][] = [
        'input' => $input,
        'want' => p03Map($labels ? $labels->all() : []),
    ];
}

$fixtures['parse_env'] = [];
foreach ([
    '',
    'not json',
    '[]',
    '[{"Config":{"Env":["A=1","B=x=y"]}}]',
    '[{"Config":{}}]',
    '[{"Config":{"Env":["A=1"]}},{"Config":{"Env":["B=2"]}}]',
    '{"Config":{"Env":["A=1"]}}',
] as $input) {
    $fixtures['parse_env'][] = [
        'input' => $input,
        'want' => p03Map(format_docker_envs_to_json($input)->all()),
    ];
}

// --- Compose helpers -------------------------------------------------------

$fixtures['compose_volume_targets'] = [];
foreach ([
    [],
    ['/data'],
    ['vol:/data:ro'],
    ['${DATA:-/data}:/x'],
    ['a:b:c,ro'],
    ['/data/'],
    ['/'],
    ['relative/path'],
    [['target' => '/var/lib', 'source' => 'x']],
    [['target' => '/a/']],
    [['source' => 'x']],
    ['/data', 'bad'],
    'notarray',
    [123],
    [null],
    [['target' => 5]],
] as $input) {
    $targets = composeServiceVolumeTargets($input);
    $fixtures['compose_volume_targets'][] = [
        'input' => $input,
        'want' => $targets === null ? null : array_values($targets),
    ];
}

$fixtures['compose_removed_volumes'] = [];
$removedVolumeMounts = implode("\n", [
    '{"name":"/proj-db-1","service":"db","imageVolumes":{"/var/lib/postgresql/data":{}},"mounts":[{"Type":"volume","Name":"uuid_dbdata","Destination":"/var/lib/postgresql/data"},{"Type":"bind","Name":"","Destination":"/data"}]}',
    '{"name":"/proj-app-1","service":"app","imageVolumes":{"/data":{}},"mounts":[{"Type":"volume","Name":"other_vol","Destination":"/data"}]}',
    'not json',
    '{"name":"/proj-x-1","service":"missing","imageVolumes":{"/x":{}},"mounts":[{"Type":"volume","Name":"uuid_x","Destination":"/x"}]}',
    '{"name":"/proj-y-1","service":"y","imageVolumes":{"/y":{}},"mounts":[{"Type":"volume","Name":"uuid_y","Destination":"/y"}]}',
    '{"name":"/proj-z-1","service":"z","imageVolumes":{"/z":{}},"mounts":[{"Type":"volume","Name":"uuid_z","Destination":"/z/"}]}',
]);
$fixtures['compose_removed_volumes'][] = [
    'mounts' => $removedVolumeMounts,
    'services' => (object) [
        'db' => ['volumes' => []],
        'app' => ['volumes' => []],
        'y' => ['volumes' => ['${UNKNOWN}:/y']],
        'z' => ['volumes' => ['zdata:/z']],
    ],
    'uuid' => 'uuid',
    'storage' => [],
    'want' => p03Map(composeContainersWithRemovedVolumes($removedVolumeMounts, [
        'db' => ['volumes' => []],
        'app' => ['volumes' => []],
        'y' => ['volumes' => ['${UNKNOWN}:/y']],
        'z' => ['volumes' => ['zdata:/z']],
    ], 'uuid', [])),
];

$removedVolumeMounts2 = "{\"name\":\"/p-db-1\",\"service\":\"db\",\"imageVolumes\":{\"/data\":{}},\"mounts\":[{\"Type\":\"volume\",\"Name\":\"uuid_data\",\"Destination\":\"/data/\"}]}\r\n{\"name\":\"/p-db-2\",\"service\":\"db\",\"imageVolumes\":{\"/data\":{}},\"mounts\":[{\"Type\":\"volume\",\"Name\":\"uuid_data\",\"Destination\":\"/data\"}]}\r\n{\"name\":\"/p-other-1\",\"service\":\"other\",\"imageVolumes\":{\"/data\":{}},\"mounts\":[{\"Type\":\"volume\",\"Name\":\"nodash_name\",\"Destination\":\"/data\"}]}";
$fixtures['compose_removed_volumes'][] = [
    'mounts' => $removedVolumeMounts2,
    'services' => (object) ['db' => ['volumes' => []]],
    'uuid' => 'uuid',
    'storage' => ['uuid_data'],
    'want' => p03Map(composeContainersWithRemovedVolumes($removedVolumeMounts2, ['db' => ['volumes' => []]], 'uuid', ['uuid_data'])),
];

$fixtures['dockerfile_port'] = [];
foreach ([
    '',
    "FROM x\nEXPOSE 3000",
    'expose 80',
    '  EXPOSE   8080/tcp  ',
    'EXPOSE 0',
    'EXPOSE 00',
    'EXPOSE $PORT',
    "EXPOSE 80\nEXPOSE 90",
    'EXPOSE',
    'EXPOSE 27017 5432',
    "\tEXPOSE\t5432",
    'FROM x
RUN echo EXPOSE 1',
] as $input) {
    $fixtures['dockerfile_port'][] = ['input' => $input, 'want' => get_port_from_dockerfile($input)];
}

$fixtures['first_compose_port'] = [];
foreach ([
    ['expose' => [8080]],
    ['ports' => ['8080:80']],
    ['ports' => ['127.0.0.1:5432:5432']],
    ['ports' => ['80/udp', '8080:80/tcp']],
    ['ports' => [['target' => 3000, 'published' => 3000]]],
    ['ports' => [['target' => 3000, 'protocol' => 'udp'], ['target' => 3001, 'protocol' => 'tcp']]],
    ['ports' => [0, 65536, 65535]],
    ['ports' => ['$PORT', 'abc:80']],
    ['ports' => [['target' => '8080']]],
    (object) [],
] as $service) {
    $fixtures['first_compose_port'][] = ['service' => $service, 'want' => firstDockerComposeServicePort($service)];
}

$fixtures['compose_service_ports'] = [];
foreach ([
    [null, 'web'],
    ['', 'web'],
    ['services: {}', 'web'],
    ["services:\n  web:\n    ports:\n      - 8080:80\n      - 8443:443", 'web'],
    ["services:\n  web:\n    expose:\n      - 3000\n    ports:\n      - '3001:3001'\n      - 3000", 'web'],
    ["services:\n  web:\n    ports: '5000:5000'", 'web'],
    ["services:\n  web:\n    ports:\n      - target: 7000\n        protocol: udp", 'web'],
    ["not: [valid", 'web'],
    ["services:\n  web:\n    image: nginx", 'db'],
] as [$compose, $service]) {
    $fixtures['compose_service_ports'][] = [
        'compose' => $compose,
        'service' => $service,
        'want' => dockerComposeServicePorts($compose, $service),
    ];
}

$fixtures['compose_service_port'] = [];
foreach ([
    [null, 'web'],
    ["services:\n  web:\n    ports:\n      - 8080:80\n      - 8443:443", 'web'],
    ["services:\n  web:\n    ports:\n      - target: 7000\n        protocol: udp", 'web'],
    ["services:\n  web:\n    image: nginx", 'db'],
] as [$compose, $service]) {
    $fixtures['compose_service_port'][] = [
        'compose' => $compose,
        'service' => $service,
        'want' => dockerComposeServicePort($compose, $service),
    ];
}

$fixtures['strip_custom_fields'] = [];
$stripInputs = [
    [],
    ['services' => []],
    ['services' => ['web' => ['image' => 'nginx', 'exclude_from_hc' => true]]],
    ['services' => ['web' => ['volumes' => ['db:/data', ['type' => 'bind', 'source' => './x', 'target' => '/x', 'content' => 'hello', 'isDirectory' => true, 'is_directory' => false]]]]],
    ['services' => ['db' => ['volumes' => ['data:/var/lib/data']], 'web' => ['image' => 'nginx', 'exclude_from_hc' => false]]],
];
foreach ($stripInputs as $input) {
    $fixtures['strip_custom_fields'][] = [
        'input' => p03Map($input),
        'want' => p03Map(stripCoolifyCustomFields($input)),
    ];
}

// --- docker run options to compose ----------------------------------------

$dockerRunInputs = [
    null,
    '',
    '--cap-add=NET_ADMIN --cap-add SYS_TIME',
    '--cap-drop ALL',
    '--privileged',
    '--privileged=false',
    '--init',
    '--init=false --read-only',
    '--pids-limit 100',
    '--pids-limit -1',
    '--shm-size=1g --hostname foo --runtime nvidia',
    '--add-host a:1.2.3.4 --add-host b:::1',
    '--ulimit nofile=1024:2048 --ulimit nproc=100',
    '--gpus all',
    '--gpus 2',
    '--gpus "device=0,1"',
    '--entrypoint "/bin/sh"',
    '--entrypoint /bin/sh',
    '--entrypoint "python -c \\"print(\'hi\')\""',
    '--security-opt seccomp=/etc/profile.json --security-opt no-new-privileges',
    '--sysctl net.ipv4.ip_forward=1',
    '--device /dev/fuse',
    '--tmpfs /tmp:rw',
    '-it',
    '-dit',
    '--interactive --tty',
    '--network host',
    '--hostname=myhost',
    '--dns 8.8.8.8 --dns 1.1.1.1',
    '--ip 10.0.0.5 --ip6 ::1',
    '--memory 1g --cpus 2',
    '--cap-add "NET_ADMIN"',
    '--env "A=b c" --network=host',
];
foreach ($dockerRunInputs as $input) {
    $fixtures['docker_run_compose'][] = [
        'input' => $input,
        'want' => p03Map(convertDockerRunToCompose($input)),
    ];
}

$fixtures['unsupported_run_options'] = [];
foreach ($dockerRunInputs as $input) {
    $fixtures['unsupported_run_options'][] = [
        'input' => $input,
        'want' => array_values(unsupportedDockerRunOptions($input)),
    ];
}

$fixtures['seccomp_mount_flags'] = [];
foreach ([
    null,
    '',
    '--security-opt seccomp=/etc/x.json',
    '--security-opt seccomp=/etc/../secret.json',
    '--security-opt seccomp=relative.json',
    '--security-opt seccomp:/etc/a.json --security-opt seccomp=/etc/b.json',
    '--security-opt seccomp=/etc/a b.json',
] as $input) {
    $fixtures['seccomp_mount_flags'][] = ['input' => $input, 'want' => seccompProfileMountFlags($input)];
}

// --- Container ownership ---------------------------------------------------

$fixtures['container_owner_uuid'] = [];
foreach ([
    [['coolify.applicationUuid' => 'uuid-1'], 'application'],
    [['coolify.applicationId' => '5', 'com.docker.compose.project' => 'proj-uuid'], 'application'],
    [['coolify.applicationId' => '5', 'com.docker.stack.namespace' => 'stack-uuid'], 'application'],
    [['coolify.applicationUuid' => '', 'coolify.applicationId' => '5'], 'application'],
    [['coolify.applicationUuid' => '   '], 'application'],
    [['coolify.applicationId' => '5'], 'application'],
    [['coolify.serviceUuid' => 'svc-uuid'], 'service'],
    [['coolify.databaseUuid' => 'db-uuid'], 'database'],
    [[], 'application'],
] as [$labels, $type]) {
    $fixtures['container_owner_uuid'][] = [
        'labels' => p03Map($labels),
        'type' => $type,
        'want' => containerOwnerUuid($labels, $type),
    ];
}

$fixtures['is_container_of_type'] = [];
foreach ([
    [['coolify.applicationUuid' => 'u'], 'application'],
    [['coolify.applicationId' => '5'], 'application'],
    [['coolify.applicationUuid' => ''], 'application'],
    [['coolify.serviceId' => '5'], 'service'],
    [['coolify.databaseUuid' => 'u'], 'database'],
    [[], 'database'],
] as [$labels, $type]) {
    $fixtures['is_container_of_type'][] = [
        'labels' => p03Map($labels),
        'type' => $type,
        'want' => isContainerOfType($labels, $type),
    ];
}

$fixtures['docker_ps_by_owner'] = [];
foreach ([
    ['application', 'uuid-1', [], '{{json .}}', true, null],
    ['service', 'uuid-2', ['label=coolify.pullRequestId=0'], '{{json .}}', false, null],
    ['database', 'uuid-3', [], '{{.ID}}', true, []],
    ['application', 'a b', ['label=x=y z'], '{{json .}}', true, ['label=legacy']],
] as [$type, $uuid, $extra, $format, $all, $legacy]) {
    $fixtures['docker_ps_by_owner'][] = [
        'type' => $type,
        'uuid' => $uuid,
        'extraFilters' => $extra,
        'format' => $format,
        'all' => $all,
        'legacyFilters' => $legacy,
        'want' => dockerPsByOwnerCommands($type, $uuid, $extra, $format, $all, $legacy),
    ];
}

$fixtures['container_ids_by_owner'] = [];
foreach ([
    ['application', 'uuid-1', [], true, null],
    ['service', 'uuid-2', ['label=x'], false, []],
    ['database', 'uuid-3', [], true, ['label=legacy']],
] as [$type, $uuid, $extra, $all, $legacy]) {
    $fixtures['container_ids_by_owner'][] = [
        'type' => $type,
        'uuid' => $uuid,
        'extraFilters' => $extra,
        'all' => $all,
        'legacyFilters' => $legacy,
        'want' => containerIdsByOwnerScript($type, $uuid, $extra, $all, $legacy),
    ];
}

$fixtures['filter_sub_containers'] = [];
$containerFixtures = [
    ['ID' => 'a', 'Labels' => 'coolify.name=web,coolify.managed=true'],
    ['ID' => 'b', 'Labels' => ['coolify.name' => 'db']],
    ['ID' => 'c', 'Labels' => 'coolify.name=web'],
    ['ID' => 'd'],
    ['ID' => 'e', 'Labels' => 'coolify.name=web2'],
];
foreach (['web', 'db', 'missing'] as $name) {
    $fixtures['filter_sub_containers'][] = [
        'containers' => $containerFixtures,
        'name' => $name,
        'want' => filterServiceSubContainersByName(collect($containerFixtures), $name)->values()->all(),
    ];
}

$fixtures['select_serving_container'] = [];
$servingFixtures = [
    [
        ['State' => 'running', 'Status' => 'Up 2 minutes (healthy)', 'CreatedAt' => '2024-01-02 03:04:05 +0000 UTC'],
        ['State' => 'running', 'Status' => 'Up 1 minute (health: starting)', 'CreatedAt' => '2024-01-02 04:04:05 +0000 UTC'],
        ['State' => 'exited', 'Status' => 'Exited (0)', 'CreatedAt' => '2024-01-02 05:04:05 +0000 UTC'],
    ],
    [
        ['State' => 'running', 'Status' => 'Up 2 minutes', 'CreatedAt' => '2024-01-02 03:04:05 +0000 UTC'],
        ['State' => 'running', 'Status' => 'Up 3 minutes', 'CreatedAt' => '2024-01-02 04:04:05 +0000 UTC'],
    ],
    [
        ['State' => 'running', 'Status' => 'Up (unhealthy)', 'CreatedAt' => '2024-01-02 05:04:05 +0000 UTC'],
        ['State' => 'running', 'Status' => 'Up', 'CreatedAt' => '2024-01-02 04:04:05 +0000 UTC'],
    ],
    [
        ['State' => 'running', 'Status' => 'Up', 'CreatedAt' => 'not a date'],
    ],
    [
        ['State' => 'exited'],
    ],
    [],
];
foreach ($servingFixtures as $containers) {
    $fixtures['select_serving_container'][] = [
        'containers' => $containers,
        'want' => selectServingContainer(collect($containers)),
    ];
}

// --- Container names -------------------------------------------------------

$fixtures['generated_container_name'] = [];
Carbon::setTestNow(Carbon::parse('2024-05-06 07:08:09', 'UTC'));
foreach ([
    [false, null, null, 0],
    [true, 'custom-internal', 'custom-prefix', 0],
    [true, null, null, 0],
    [false, null, 'prefix', 12],
    [true, '', 'prefix', 7],
] as [$consistent, $internal, $prefix, $pullRequestId]) {
    $application = new Application(['uuid' => 'app-uuid']);
    $application->setRelation('settings', new ApplicationSetting([
        'is_consistent_container_name_enabled' => $consistent,
        'custom_internal_name' => $internal,
        'custom_container_name_prefix' => $prefix,
    ]));
    $fixtures['generated_container_name'][] = [
        'consistent' => $consistent,
        'customInternalName' => $internal,
        'customPrefix' => $prefix,
        'pullRequestId' => $pullRequestId,
        'want' => generateApplicationContainerName($application, $pullRequestId),
    ];
}
Carbon::setTestNow();

$fixtures['is_generated_container_name'] = [];
foreach ([
    'app-20240102T030405',
    'app-202401020304',
    'app-2024',
    'app-20240102T03040',
    'x-1234567890123',
    '-20240102T030405',
    '20240102T030405',
    '',
] as $input) {
    $fixtures['is_generated_container_name'][] = ['input' => $input, 'want' => isGeneratedContainerName($input)];
}

// --- Database image detection ---------------------------------------------

$fixtures['is_database_image'] = [];
foreach ([
    [null, null],
    ['postgres', null],
    ['docker.io/library/postgres:16', null],
    ['postgres:16-alpine', null],
    ['ghcr.io/postgrest/postgrest', null],
    ['postgrest/postgrest', null],
    ['supertokens/supertokens-postgresql', ['ports' => ['3567:3567']]],
    ['supertokens/supertokens-postgresql', ['environment' => ['POSTGRES_PASSWORD=x'], 'ports' => ['5432:5432']]],
    ['mysql', ['depends_on' => ['db' => ['condition' => 'service_started']]]],
    ['redis', ['healthcheck' => ['test' => ['CMD', 'curl', '-f', 'http://localhost']]]],
    ['redis', ['healthcheck' => ['test' => ['CMD', 'redis-cli', 'ping']], 'ports' => ['6379:6379']]],
    ['myapp', null],
    ['supabase/postgres', ['environment' => ['APP_NAME=x'], 'depends_on' => ['db' => []]]],
    ['timescaledb/timescaledb', null],
    ['influxdb:1.8', null],
    ['node:20', ['ports' => ['3306:3306']]],
    ['postgres', ['environment' => ['SERVICE_FQDN_POSTGRES=db'], 'depends_on' => ['postgres' => []]]],
] as [$image, $config]) {
    $fixtures['is_database_image'][] = [
        'image' => $image,
        'serviceConfig' => $config === null ? null : p03Map($config),
        'want' => isDatabaseImage($image, $config),
    ];
}

$json = json_encode(
    $fixtures,
    JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_PRESERVE_ZERO_FRACTION
);
if ($json === false) {
    fwrite(STDERR, 'encode fixtures: '.json_last_error_msg().PHP_EOL);
    exit(1);
}

file_put_contents($dir.'/fixtures.json', $json.PHP_EOL);

echo 'wrote '.$dir.'/fixtures.json'.PHP_EOL;
