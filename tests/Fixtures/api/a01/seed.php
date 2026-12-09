<?php

/**
 * Seed of the OtherController, TeamController, and SecurityController area
 * (task A-01).
 *
 * Two ordinary teams, the instance root team, and a token per role and
 * ability. Fixed ids, fixed uuids, fixed keys, and fixed secrets keep the
 * recorded cases byte for byte stable between runs.
 *
 * @var Application $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Application;
use Illuminate\Support\Facades\DB;

const A01_OWN_KEY = <<<'KEY'
-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW
QyNTUxOQAAACBMhGlcWFowueKk65m4heCeK1dBRTSES71+deEEMsaEiwAAAJBeKlwuXipc
LgAAAAtzc2gtZWQyNTUxOQAAACBMhGlcWFowueKk65m4heCeK1dBRTSES71+deEEMsaEiw
AAAEAplJKtI0O6k7pJEUv4oyUlooK72BlY0gRhWa6L10TA2EyEaVxYWjC54qTrmbiF4J4r
V0FFNIRLvX514QQyxoSLAAAAC2ZpeHR1cmUtb3duAQI=
-----END OPENSSH PRIVATE KEY-----
KEY;

const A01_WEAK_KEY = <<<'KEY'
-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAABFwAAAAdzc2gtcn
NhAAAAAwEAAQAAAQEAx9q6pLuoE8qCAbew2rSbR/ldmn1AgQyY/CMzmyUsLo+TLaCgliHW
cZQAPyGJpZ6HlxX6FC6d2Prh7tZcdHpCKQjWNS2xkBq8Us+6KaB31AGDaDm38HWBKIuVHa
zmRJKwWTij22nv+0BI/I8a1LbcZgmlq9xogOX/12PFslepUy6WNWO1XTLcllBleoW33awd
vRbierKHsF3zKkVhjiSAWLum1rmc+Eet2O3K/NVPMoNb7jlTeHyFcUpBs03VC0sPclt6Ny
+iuTrM//ZK2+pGvS6RIRni+YsP28XT8e5ryQroR9lQsUxk90mBtBd6OFEP6UBTNYtRWNYn
Czm425DceQAAA8ju63NY7utzWAAAAAdzc2gtcnNhAAABAQDH2rqku6gTyoIBt7DatJtH+V
2afUCBDJj8IzObJSwuj5MtoKCWIdZxlAA/IYmlnoeXFfoULp3Y+uHu1lx0ekIpCNY1LbGQ
GrxSz7opoHfUAYNoObfwdYEoi5UdrOZEkrBZOKPbae/7QEj8jxrUttxmCaWr3GiA5f/XY8
WyV6lTLpY1Y7VdMtyWUGV6hbfdrB29FuJ6soewXfMqRWGOJIBYu6bWuZz4R63Y7cr81U8y
g1vuOVN4fIVxSkGzTdULSw9yW3o3L6K5Osz/9krb6ka9LpEhGeL5iw/bxdPx7mvJCuhH2V
CxTGT3SYG0F3o4UQ/pQFM1i1FY1icLObjbkNx5AAAAAwEAAQAAAQAXMo1Nh7anrW7Psjml
+Sa5APnbb8Rn9kVfptpbnMH3GZU0y5s4Me9JOauZqFPo1HDamaNwakTKJbzJ0zniDzrUto
DepVIh7uiDGDd8k3K1OgO9uk1ebNU0FpeVXTdRKFGt2YQzeKVxXXHbVuT/YcZNVbtUKn46
z/eVUbBl1gUCcYYsDv7sbPoA83bzFJrYSKK7UG0d9ZqzEZo4H+IH0iw+RDOdFPGzogvvwQ
cDTPIQSLEnn4J2IP42BoAifyuMzCAtBCnnIEItYzKKZ0Pa22z+JXx+1HjkrTjhBi9yvQtI
z8Dd9FzxGFTuy7W9lkfWGIbM4hZeS+ym/Qv86LNEz/GBAAAAgQCrcbWxfAEmjmQpNpl/TR
l/xkXPIiacgYfrxbMd1gPyGwUG8kWM7oJFfBDkZq0bR06STNEUFL41FP2abgJ5yJjJoXyj
t4t2aoOWRlePt6REhFwIT72bWbc1JJHPWM70+MxqS4fwj0uajIJ12ecFMyJZf+JI7c6yNf
sPxRlymcG6kgAAAIEA9msQzXEu4iy2orjPJ8mUM0pdOBcmxlkGlrilUi6uIQW7trw0dYFV
e1y7jayeULXm2E8YX7xcfS8N0gOVxX/LTbBnR8vJRtonzbFDM38+lk7GTOomo+G9Fxbj2A
IQHql8X5+bscMeyJ/ZcIZXsbuG9Lwq7H1Eg3J0VsCGgTXgzpEAAACBAM+gJpXT2xvVI/pV
XWJhlKJUvCQzVIqzCT4H0OtXHAuDT5DBJu60tUyj8SDdhqwyag2fcWFjorI9kWe+jL9ZtA
Vt8az5i6uKW0DPXMMXGZsKz7HhPI1uwrZ/Yv6hviDF796mprkqGvdEq9nPJjWUGVROM797
7TAAgdGSdY8HAXNpAAAADGZpeHR1cmUtd2VhawECAwQFBg==
-----END OPENSSH PRIVATE KEY-----
KEY;

const A01_OTHER_KEY = <<<'KEY'
-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW
QyNTUxOQAAACD3iTk8ENb4x172ssNDL6eDekka2HyJmmNvkC4VeY2zIQAAAJCWlwBqlpcA
agAAAAtzc2gtZWQyNTUxOQAAACD3iTk8ENb4x172ssNDL6eDekka2HyJmmNvkC4VeY2zIQ
AAAEAW5dAuzsz0Mgiq+FZAOBlYQQVuGO5lzCwDdxnpSdIoyveJOTwQ1vjHXvayw0Mvp4N6
SRrYfImaY2+QLhV5jbMhAAAADWZpeHR1cmUtb3RoZXI=
-----END OPENSSH PRIVATE KEY-----
KEY;

InstanceSettings::unguarded(static function (): void {
    InstanceSettings::updateOrCreate(['id' => 0], [
        'is_api_enabled' => true,
        'is_mcp_server_enabled' => false,
    ]);
});

$rootTeam = Team::forceCreate([
    'id' => 0,
    'name' => 'Root Team',
    'personal_team' => false,
    'show_boarding' => false,
]);
$alphaTeam = Team::forceCreate([
    'id' => 10,
    'name' => 'Team Alpha',
    'description' => 'The team of the fixtures',
    'personal_team' => false,
    'show_boarding' => false,
]);
$betaTeam = Team::forceCreate([
    'id' => 20,
    'name' => 'Team Beta',
    'personal_team' => false,
    'show_boarding' => false,
]);

// The created event of a user makes a personal team. The fixture names its
// teams itself, so the event stays off and the memberships are explicit.
$root = User::withoutEvents(static fn () => User::forceCreate([
    'id' => 0,
    'name' => 'Root User',
    'email' => 'root@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 0,
]));
$alice = User::withoutEvents(static fn () => User::forceCreate([
    'id' => 10,
    'name' => 'Alice Owner',
    'email' => 'alice@example.com',
    'password' => bcrypt('password'),
    'email_verified_at' => '2026-01-01 00:00:00',
    'current_team_id' => 10,
]));
$mia = User::withoutEvents(static fn () => User::forceCreate([
    'id' => 11,
    'name' => 'Mia Member',
    'email' => 'mia@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]));
$bob = User::withoutEvents(static fn () => User::forceCreate([
    'id' => 20,
    'name' => 'Bob Other',
    'email' => 'bob@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 20,
]));

$root->teams()->attach($rootTeam->id, ['role' => 'owner']);
$alice->teams()->attach($alphaTeam->id, ['role' => 'owner']);
$mia->teams()->attach($alphaTeam->id, ['role' => 'member']);
$bob->teams()->attach($betaTeam->id, ['role' => 'owner']);

PrivateKey::forceCreate([
    'id' => 30,
    'uuid' => 'a01-key-own',
    'name' => 'Fixture Own Key',
    'description' => 'A key the team uses',
    'private_key' => A01_OWN_KEY,
    'team_id' => 10,
]);
PrivateKey::forceCreate([
    'id' => 31,
    'uuid' => 'a01-key-weak',
    'name' => 'Fixture Weak Key',
    'private_key' => A01_WEAK_KEY,
    'team_id' => 10,
]);
PrivateKey::forceCreate([
    'id' => 32,
    'uuid' => 'a01-key-other',
    'name' => 'Fixture Other Team Key',
    'private_key' => A01_OTHER_KEY,
    'team_id' => 20,
]);
PrivateKey::forceCreate([
    'id' => 33,
    'uuid' => 'a01-key-delete',
    'name' => 'Fixture Deletable Key',
    'private_key' => A01_OTHER_KEY,
    'team_id' => 10,
]);

S3Storage::forceCreate([
    'id' => 40,
    'uuid' => 'a01-storage',
    'name' => 'Fixture Storage',
    'key' => 'fixture-access-key',
    'secret' => 'fixture-secret',
    'bucket' => 'fixture-bucket',
    'team_id' => 10,
    'private_key_id' => 30,
]);

foreach (['teams', 'users', 'team_user', 'personal_access_tokens', 'private_keys', 's3_storages'] as $table) {
    apiFixtureSyncSequence($table);
}

// The schema dump is the current schema, so recording every migration of the
// checkout as run matches an installed instance. Without it, the healthcheck
// reports the database as un-migrated.
$migrationNames = array_map(
    static fn (string $file): string => basename($file, '.php'),
    glob(base_path('database/migrations/*.php')) ?: [],
);
$migrationRows = [];
foreach ($migrationNames as $index => $migrationName) {
    $migrationRows[] = ['id' => $index + 1, 'migration' => $migrationName, 'batch' => 1];
}
foreach (array_chunk($migrationRows, 200) as $chunk) {
    DB::table('migrations')->insert($chunk);
}
apiFixtureSyncSequence('migrations');

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'other_team' => 20,
        'key' => 'a01-key-own',
        'weak_key' => 'a01-key-weak',
        'other_key' => 'a01-key-other',
        'delete_key' => 'a01-key-delete',
    ],
    'keys' => [
        'new' => base64_encode(<<<'KEY'
-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW
QyNTUxOQAAACCel1aRfoJxROR9uuHDO0L8XSf7feu9xQsVh3L1n5ru7gAAAJAkQBNbJEAT
WwAAAAtzc2gtZWQyNTUxOQAAACCel1aRfoJxROR9uuHDO0L8XSf7feu9xQsVh3L1n5ru7g
AAAED6ym3v+6NRqeZcHwnNOv7OBG+vRQdp6UbhPoT40ge6z56XVpF+gnFE5H264cM7Qvxd
J/t9673FCxWHcvWfmu7uAAAAC2ZpeHR1cmUtbmV3AQI=
-----END OPENSSH PRIVATE KEY-----
KEY),
        'own' => base64_encode(A01_OWN_KEY."\n"),
        'invalid' => base64_encode('this is not a private key'),
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a01-read-secret-000000000000000000000000'),
        'read_sensitive' => apiFixtureToken(2, 10, '10', ['read', 'read:sensitive'], 'a01-sensitive-secret-000000000000000000'),
        'write' => apiFixtureToken(3, 10, '10', ['write'], 'a01-write-secret-00000000000000000000000'),
        'delete' => apiFixtureToken(4, 10, '10', ['delete'], 'a01-delete-secret-0000000000000000000000'),
        'member_read' => apiFixtureToken(5, 11, '10', ['read'], 'a01-member-read-secret-0000000000000000'),
        'member_write' => apiFixtureToken(6, 11, '10', ['write'], 'a01-member-write-secret-000000000000000'),
        'other_read' => apiFixtureToken(7, 20, '20', ['read'], 'a01-other-read-secret-00000000000000000'),
        'root_read' => apiFixtureToken(8, 0, '0', ['read'], 'a01-root-read-secret-0000000000000000000'),
        'root_write' => apiFixtureToken(9, 0, '0', ['write'], 'a01-root-write-secret-000000000000000000'),
    ],
];
