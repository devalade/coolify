<?php

/**
 * Requests of the A-20 canvas area, in execution order.
 *
 * The canvas API is called by the browser with its session (no bearer token),
 * so every case carries the session cookie of the recorded user and the
 * X-Canvas-Team header of the canvas page.
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

use Illuminate\Cookie\CookieValuePrefix;

// The canvas routes read the session, whose rows the seed wrote in the PHP
// format. The recorder's environment defaults to the array driver, which holds
// nothing between processes.
config(['session.driver' => 'database']);

/**
 * The Cookie header that names a seeded session, encrypted as the
 * EncryptCookies middleware expects it.
 */
function a20Cookie(string $id): string
{
    $name = config('session.cookie');
    $encrypter = app('encrypter');

    return $name.'='.$encrypter->encrypt(CookieValuePrefix::create($name, $encrypter->getKey()).$id, false);
}

/** @var array<string, string> $cookies */
$cookies = [
    'admin' => a20Cookie((string) $seed['session']['admin']),
    'member' => a20Cookie((string) $seed['session']['member']),
];

$team = (string) $seed['ids']['team'];
$otherTeam = (string) $seed['ids']['other_team'];

/**
 * One canvas case: JSON in, the session of $user (none when $user is null), the
 * canvas team header.
 *
 * @param  array<string, mixed>|null  $body
 * @return array<string, mixed>
 */
$case = function (string $name, string $method, string $path, string $team, ?array $body = null, ?string $user = 'admin') use ($cookies, $seed): array {
    $request = [
        'name' => $name,
        'method' => $method,
        'path' => $path,
        'headers' => [
            'Accept' => 'application/json',
            'X-Requested-With' => 'XMLHttpRequest',
            'X-CSRF-TOKEN' => (string) $seed['ids']['csrf'],
            'X-Canvas-Team' => $team,
        ],
    ];
    if ($user !== null) {
        $request['headers']['Cookie'] = $cookies[$user];
        $request['user'] = $user;
    }
    if ($body !== null) {
        $request['headers']['Content-Type'] = 'application/json';
        $request['body'] = json_encode($body, JSON_UNESCAPED_SLASHES);
    }

    return $request;
};

$project = '/canvas/api/projects/'.$seed['ids']['project'];
$environment = $project.'/environments/'.$seed['ids']['production'];
$otherEnvironment = $project.'/environments/'.$seed['ids']['staging'];

return [
    $case('projects-canvas-no-session', 'GET', '/canvas/api/projects/canvas', $team, null, null),
    $case('projects-canvas', 'GET', '/canvas/api/projects/canvas', $team),
    $case('projects-canvas-member', 'GET', '/canvas/api/projects/canvas', $team, null, 'member'),
    $case('projects-canvas-missing-team', 'GET', '/canvas/api/projects/canvas', 'not-a-team'),
    $case('projects-canvas-not-a-member', 'GET', '/canvas/api/projects/canvas', $otherTeam),
    $case('project-canvas', 'GET', $project.'/canvas', $team),
    $case('project-canvas-by-foreign-team', 'GET', $project.'/canvas', $otherTeam),
    $case('project-canvas-not-found', 'GET', '/canvas/api/projects/unknown/canvas', $team),
    $case('project-canvas-bare', 'GET', '/canvas/api/projects/'.$seed['ids']['bare'].'/canvas', $team),
    $case('projects-canvas-positions', 'PATCH', '/canvas/api/projects/canvas/positions', $team, [
        'positions' => [
            $seed['ids']['project'] => ['x' => 640, 'y' => -120],
            $seed['ids']['foreign'] => ['x' => 5, 'y' => 5],
        ],
    ]),
    $case('projects-canvas-positions-invalid', 'PATCH', '/canvas/api/projects/canvas/positions', $team, [
        'positions' => [$seed['ids']['project'] => ['x' => 'left', 'y' => 999999999]],
    ]),
    $case('projects-canvas-positions-member', 'PATCH', '/canvas/api/projects/canvas/positions', $team, [
        'positions' => [$seed['ids']['project'] => ['x' => 10, 'y' => 10]],
    ], 'member'),
    $case('environment-canvas', 'GET', $environment.'/canvas', $team),
    $case('environment-canvas-by-name', 'GET', $project.'/environments/production/canvas', $team),
    $case('environment-canvas-member', 'GET', $environment.'/canvas', $team, null, 'member'),
    $case('environment-canvas-not-found', 'GET', $project.'/environments/unknown/canvas', $team),
    $case('environment-canvas-positions', 'PATCH', $environment.'/canvas/positions', $team, [
        'positions' => [
            $seed['ids']['storefront'] => ['x' => -300, 'y' => 400],
            $seed['ids']['orders'] => ['x' => 9, 'y' => 9],
            'unknown' => ['x' => 'not-a-number'],
        ],
    ]),
    $case('environment-canvas-positions-invalid', 'PATCH', $environment.'/canvas/positions', $team, [
        'positions' => [$seed['ids']['storefront'] => ['x' => 100001, 'y' => 0]],
    ]),
    $case('environment-canvas-positions-empty', 'PATCH', $environment.'/canvas/positions', $team, [
        'unexpected' => true,
    ]),
    $case('environment-canvas-positions-member', 'PATCH', $environment.'/canvas/positions', $team, [
        'positions' => [$seed['ids']['storefront'] => ['x' => 1, 'y' => 1]],
    ], 'member'),
    $case('environment-canvas-link-create', 'POST', $environment.'/canvas/links', $team, [
        'source' => $seed['ids']['database'],
        'target' => $seed['ids']['storefront'],
        'label' => '  uses  ',
    ]),
    $case('environment-canvas-link-duplicate', 'POST', $environment.'/canvas/links', $team, [
        'source' => $seed['ids']['database'],
        'target' => $seed['ids']['storefront'],
    ]),
    $case('environment-canvas-link-itself', 'POST', $environment.'/canvas/links', $team, [
        'source' => $seed['ids']['storefront'],
        'target' => $seed['ids']['storefront'],
    ]),
    $case('environment-canvas-link-foreign-resource', 'POST', $otherEnvironment.'/canvas/links', $team, [
        'source' => $seed['ids']['orders'],
        'target' => $seed['ids']['storefront'],
    ]),
    $case('environment-canvas-link-extra-field', 'POST', $environment.'/canvas/links', $team, [
        'source' => $seed['ids']['database'],
        'target' => $seed['ids']['storefront'],
        'colour' => 'red',
    ]),
    $case('environment-canvas-link-update', 'PATCH', $environment.'/canvas/links/'.$seed['ids']['link'], $team, [
        'label' => 'reads',
    ]),
    $case('environment-canvas-link-update-not-found', 'PATCH', $environment.'/canvas/links/unknown', $team, [
        'label' => 'x',
    ]),
    $case('environment-canvas-link-update-extra-field', 'PATCH', $environment.'/canvas/links/'.$seed['ids']['link'], $team, [
        'label' => 'x',
        'source' => 'y',
    ]),
    $case('environment-canvas-link-delete', 'DELETE', $environment.'/canvas/links/'.$seed['ids']['link'], $team),
    $case('environment-canvas-link-delete-not-found', 'DELETE', $environment.'/canvas/links/unknown', $team),
    $case('servers-canvas', 'GET', '/canvas/api/servers/canvas', $team),
    $case('servers-canvas-member', 'GET', '/canvas/api/servers/canvas', $team, null, 'member'),
    $case('servers-canvas-positions', 'PATCH', '/canvas/api/servers/canvas/positions', $team, [
        'positions' => [
            $seed['ids']['server'] => ['x' => 20, 'y' => 30],
            'empty' => ['x' => 1, 'y' => 1],
        ],
    ]),
    $case('dashboard-canvas', 'GET', '/canvas/api/dashboard/canvas', $team),
    $case('server-canvas', 'GET', '/canvas/api/servers/'.$seed['ids']['server'].'/canvas', $team),
    $case('server-canvas-not-found', 'GET', '/canvas/api/servers/unknown/canvas', $team),
    $case('tags-canvas', 'GET', '/canvas/api/tags/canvas', $team),
    $case('tags-canvas-member', 'GET', '/canvas/api/tags/canvas', $team, null, 'member'),
    $case('tags-canvas-link-create', 'POST', '/canvas/api/tags/canvas/links', $team, [
        'source' => 'tag:'.$seed['ids']['tag_frontend'],
        'target' => $seed['ids']['database'],
    ]),
    $case('tags-canvas-link-duplicate', 'POST', '/canvas/api/tags/canvas/links', $team, [
        'source' => 'tag:'.$seed['ids']['tag_frontend'],
        'target' => $seed['ids']['storefront'],
    ]),
    $case('tags-canvas-link-unknown-source', 'POST', '/canvas/api/tags/canvas/links', $team, [
        'source' => $seed['ids']['storefront'],
        'target' => $seed['ids']['storefront'],
    ]),
    $case('tags-canvas-link-delete', 'DELETE', '/canvas/api/tags/canvas/links/tag:'.$seed['ids']['tag_frontend'].'|'.$seed['ids']['storefront'], $team),
    $case('tags-canvas-link-delete-not-found', 'DELETE', '/canvas/api/tags/canvas/links/tag:'.$seed['ids']['tag_backend'].'|'.$seed['ids']['storefront'], $team),
    $case('shared-variables-team-canvas', 'GET', '/canvas/api/shared-variables/team/canvas', $team),
    $case('shared-variables-team-canvas-member', 'GET', '/canvas/api/shared-variables/team/canvas', $team, null, 'member'),
    $case('shared-variables-project-canvas', 'GET', '/canvas/api/shared-variables/project/'.$seed['ids']['project'].'/canvas', $team),
    $case('shared-variables-environment-canvas', 'GET', '/canvas/api/shared-variables/environment/'.$seed['ids']['production'].'/canvas', $team),
    $case('shared-variables-server-canvas', 'GET', '/canvas/api/shared-variables/server/'.$seed['ids']['server'].'/canvas', $team),
    $case('shared-variables-server-canvas-not-found', 'GET', '/canvas/api/shared-variables/server/unknown/canvas', $team),
    $case('shared-variables-team-link-create', 'POST', '/canvas/api/shared-variables/team/canvas/links', $team, [
        'source' => 'variable:400',
        'target' => $seed['ids']['service'],
    ]),
    $case('shared-variables-team-link-duplicate', 'POST', '/canvas/api/shared-variables/team/canvas/links', $team, [
        'source' => 'variable:400',
        'target' => $seed['ids']['storefront'],
    ]),
    $case('shared-variables-team-link-unknown', 'POST', '/canvas/api/shared-variables/team/canvas/links', $team, [
        'source' => 'variable:999',
        'target' => $seed['ids']['storefront'],
    ]),
    $case('shared-variables-team-link-embedded', 'DELETE', '/canvas/api/shared-variables/team/canvas/links/variable:400|'.$seed['ids']['storefront'], $team),
    $case('shared-variables-team-link-delete', 'DELETE', '/canvas/api/shared-variables/team/canvas/links/variable:400|'.$seed['ids']['database'], $team),
    $case('shared-variables-team-link-delete-not-found', 'DELETE', '/canvas/api/shared-variables/team/canvas/links/variable:400|'.$seed['ids']['orders'], $team),
    $case('shared-variables-team-canvas-after', 'GET', '/canvas/api/shared-variables/team/canvas', $team),
];
