<?php

/**
 * Requests of the DNS, integration token, audit event, and vulnerability area
 * (task A-19).
 *
 * The audit list cases run first, before any case that writes an audit row
 * (a denied permission, a deleted token), so the recorded page holds only the
 * rows of the seed. Every endpoint has its success, the 401 of a request
 * without a token, the 403 of a token without the ability or of a member who
 * may not change the team, the 404 of another team's resource, and the 422 of
 * a body or query that the endpoint rejects. A DNS change that would reach
 * Cloudflare, and a token that the provider must verify, are covered by their
 * validation and permission answers only: a success would need a live provider
 * account.
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

$json = ['Accept' => 'application/json', 'Content-Type' => 'application/json'];
$accept = ['Accept' => 'application/json'];

$bearer = static fn (string $token): array => ['Authorization' => 'Bearer '.$token];

return [
    // Audit events. The list cases come before the denied ones, which write rows.
    [
        'name' => 'audit-events',
        'method' => 'GET',
        'path' => '/api/v1/audit-events',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'audit-events-no-token',
        'method' => 'GET',
        'path' => '/api/v1/audit-events',
        'headers' => $accept,
    ],
    [
        'name' => 'audit-events-sensitive',
        'method' => 'GET',
        'path' => '/api/v1/audit-events',
        'headers' => $accept + $bearer($seed['tokens']['sensitive']),
    ],
    [
        'name' => 'audit-events-filter-action',
        'method' => 'GET',
        'path' => '/api/v1/audit-events',
        'query' => 'action=started',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'audit-events-filter-source',
        'method' => 'GET',
        'path' => '/api/v1/audit-events',
        'query' => 'source=ui',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'audit-events-search',
        'method' => 'GET',
        'path' => '/api/v1/audit-events',
        'query' => 'search=Renamed',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'audit-events-pagination',
        'method' => 'GET',
        'path' => '/api/v1/audit-events',
        'query' => 'per_page=2&page=2',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'audit-events-invalid-source',
        'method' => 'GET',
        'path' => '/api/v1/audit-events',
        'query' => 'source=bogus',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'audit-events-invalid-per-page',
        'method' => 'GET',
        'path' => '/api/v1/audit-events',
        'query' => 'per_page=0',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'audit-events-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/audit-events',
        'headers' => $accept + $bearer($seed['tokens']['write']),
    ],
    [
        'name' => 'audit-events-member',
        'method' => 'GET',
        'path' => '/api/v1/audit-events',
        'headers' => $accept + $bearer($seed['tokens']['member_read']),
    ],

    // DNS zones of the team.
    [
        'name' => 'dns-zones',
        'method' => 'GET',
        'path' => '/api/v1/dns/zones',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'dns-zones-no-token',
        'method' => 'GET',
        'path' => '/api/v1/dns/zones',
        'headers' => $accept,
    ],
    [
        'name' => 'dns-zones-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/dns/zones',
        'headers' => $accept + $bearer($seed['tokens']['write']),
    ],
    [
        'name' => 'dns-zones-member',
        'method' => 'GET',
        'path' => '/api/v1/dns/zones',
        'headers' => $accept + $bearer($seed['tokens']['member_read']),
    ],

    // DNS of an application.
    [
        'name' => 'application-dns',
        'method' => 'GET',
        'path' => '/api/v1/applications/'.$seed['ids']['application'].'/dns',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'application-dns-no-token',
        'method' => 'GET',
        'path' => '/api/v1/applications/'.$seed['ids']['application'].'/dns',
        'headers' => $accept,
    ],
    [
        'name' => 'application-dns-other-team',
        'method' => 'GET',
        'path' => '/api/v1/applications/'.$seed['ids']['other_application'].'/dns',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'application-dns-member',
        'method' => 'GET',
        'path' => '/api/v1/applications/'.$seed['ids']['application'].'/dns',
        'headers' => $accept + $bearer($seed['tokens']['member_read']),
    ],
    [
        'name' => 'application-dns-create-not-a-domain',
        'method' => 'POST',
        'path' => '/api/v1/applications/'.$seed['ids']['application'].'/dns',
        'headers' => $json + $bearer($seed['tokens']['read_write']),
        'body' => '{"hostname":"not-saved.example.com"}',
    ],
    [
        'name' => 'application-dns-create-missing-hostname',
        'method' => 'POST',
        'path' => '/api/v1/applications/'.$seed['ids']['application'].'/dns',
        'headers' => $json + $bearer($seed['tokens']['read_write']),
        'body' => '{"address":"198.51.100.7"}',
    ],
    [
        'name' => 'application-dns-create-not-allowed-field',
        'method' => 'POST',
        'path' => '/api/v1/applications/'.$seed['ids']['application'].'/dns',
        'headers' => $json + $bearer($seed['tokens']['read_write']),
        'body' => '{"hostname":"app.example.com","proxied":true}',
    ],
    [
        'name' => 'application-dns-create-member',
        'method' => 'POST',
        'path' => '/api/v1/applications/'.$seed['ids']['application'].'/dns',
        'headers' => $json + $bearer($seed['tokens']['member_write']),
        'body' => '{"hostname":"app.example.com"}',
    ],
    [
        'name' => 'application-dns-replace-missing-fields',
        'method' => 'POST',
        'path' => '/api/v1/applications/'.$seed['ids']['application'].'/dns/replace',
        'headers' => $json + $bearer($seed['tokens']['read_write']),
        'body' => '{"hostname":"app.example.com"}',
    ],
    [
        'name' => 'application-dns-replace-other-team',
        'method' => 'POST',
        'path' => '/api/v1/applications/'.$seed['ids']['other_application'].'/dns/replace',
        'headers' => $json + $bearer($seed['tokens']['read_write']),
        'body' => '{"hostname":"app.example.com","record_id":"record-a19-alpha","current":"198.51.100.7"}',
    ],
    [
        'name' => 'application-dns-release-still-used',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/'.$seed['ids']['application'].'/dns/'.$seed['ids']['used_hostname'],
        'headers' => $accept + $bearer($seed['tokens']['delete']),
    ],
    [
        'name' => 'application-dns-release-no-record',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/'.$seed['ids']['application'].'/dns/'.$seed['ids']['absent_hostname'],
        'headers' => $accept + $bearer($seed['tokens']['delete']),
    ],
    [
        'name' => 'application-dns-release-member',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/'.$seed['ids']['application'].'/dns/'.$seed['ids']['absent_hostname'],
        'headers' => $accept + $bearer($seed['tokens']['member_write']),
    ],

    // DNS of a service.
    [
        'name' => 'service-dns',
        'method' => 'GET',
        'path' => '/api/v1/services/'.$seed['ids']['service'].'/dns',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'service-dns-other-team',
        'method' => 'GET',
        'path' => '/api/v1/services/'.$seed['ids']['unknown_uuid'].'/dns',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'service-dns-release-still-used',
        'method' => 'DELETE',
        'path' => '/api/v1/services/'.$seed['ids']['service'].'/dns/'.$seed['ids']['service_hostname'],
        'headers' => $accept + $bearer($seed['tokens']['delete']),
    ],
    [
        'name' => 'service-dns-create-not-a-domain',
        'method' => 'POST',
        'path' => '/api/v1/services/'.$seed['ids']['service'].'/dns',
        'headers' => $json + $bearer($seed['tokens']['read_write']),
        'body' => '{"hostname":"not-saved.example.com"}',
    ],

    // Integration tokens.
    [
        'name' => 'integration-tokens',
        'method' => 'GET',
        'path' => '/api/v1/security/integration-tokens',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'integration-tokens-no-token',
        'method' => 'GET',
        'path' => '/api/v1/security/integration-tokens',
        'headers' => $accept,
    ],
    [
        'name' => 'integration-tokens-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/security/integration-tokens',
        'headers' => $accept + $bearer($seed['tokens']['write']),
    ],
    [
        'name' => 'integration-tokens-member',
        'method' => 'GET',
        'path' => '/api/v1/security/integration-tokens',
        'headers' => $accept + $bearer($seed['tokens']['member_read']),
    ],
    [
        'name' => 'integration-token-show',
        'method' => 'GET',
        'path' => '/api/v1/security/integration-tokens/'.$seed['ids']['cloudflare_token'],
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'integration-token-show-doppler',
        'method' => 'GET',
        'path' => '/api/v1/security/integration-tokens/'.$seed['ids']['doppler_token'],
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'integration-token-show-other-team',
        'method' => 'GET',
        'path' => '/api/v1/security/integration-tokens/'.$seed['ids']['other_token'],
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'integration-token-create-missing-fields',
        'method' => 'POST',
        'path' => '/api/v1/security/integration-tokens',
        'headers' => $json + $bearer($seed['tokens']['read_write']),
        'body' => '{"provider":"cloudflare"}',
    ],
    [
        'name' => 'integration-token-create-invalid-provider',
        'method' => 'POST',
        'path' => '/api/v1/security/integration-tokens',
        'headers' => $json + $bearer($seed['tokens']['read_write']),
        'body' => '{"provider":"gitlab","name":"GitLab","token":"secret"}',
    ],
    [
        'name' => 'integration-token-create-tunnel-without-dns',
        'method' => 'POST',
        'path' => '/api/v1/security/integration-tokens',
        'headers' => $json + $bearer($seed['tokens']['read_write']),
        'body' => '{"provider":"cloudflare","name":"Tunnel","token":"cf-secret","capabilities":["tunnel"]}',
    ],
    [
        'name' => 'integration-token-create-not-allowed-field',
        'method' => 'POST',
        'path' => '/api/v1/security/integration-tokens',
        'headers' => $json + $bearer($seed['tokens']['read_write']),
        'body' => '{"provider":"cloudflare","name":"Alpha","token":"cf-secret","zone_id":"zone-1"}',
    ],
    [
        'name' => 'integration-token-create-member',
        'method' => 'POST',
        'path' => '/api/v1/security/integration-tokens',
        'headers' => $json + $bearer($seed['tokens']['member_write']),
        'body' => '{"provider":"cloudflare","name":"Alpha","token":"cf-secret"}',
    ],
    [
        'name' => 'integration-token-update-name',
        'method' => 'PATCH',
        'path' => '/api/v1/security/integration-tokens/'.$seed['ids']['doppler_token'],
        'headers' => $json + $bearer($seed['tokens']['read_write']),
        'body' => '{"name":"Alpha Doppler Renamed"}',
    ],
    [
        'name' => 'integration-token-update-metadata-prohibited',
        'method' => 'PATCH',
        'path' => '/api/v1/security/integration-tokens/'.$seed['ids']['cloudflare_token'],
        'headers' => $json + $bearer($seed['tokens']['read_write']),
        'body' => '{"metadata":{"base_url":"https://example.com"}}',
    ],
    [
        'name' => 'integration-token-update-not-allowed-field',
        'method' => 'PATCH',
        'path' => '/api/v1/security/integration-tokens/'.$seed['ids']['doppler_token'],
        'headers' => $json + $bearer($seed['tokens']['read_write']),
        'body' => '{"provider":"cloudflare"}',
    ],
    [
        'name' => 'integration-token-update-connection-without-secret',
        'method' => 'PATCH',
        'path' => '/api/v1/security/integration-tokens/'.$seed['ids']['infisical_token'],
        'headers' => $json + $bearer($seed['tokens']['read_write']),
        'body' => '{"metadata":{"base_url":"https://other.example.com"}}',
    ],
    [
        'name' => 'integration-token-update-other-team',
        'method' => 'PATCH',
        'path' => '/api/v1/security/integration-tokens/'.$seed['ids']['other_token'],
        'headers' => $json + $bearer($seed['tokens']['read_write']),
        'body' => '{"name":"Not Mine"}',
    ],
    [
        'name' => 'integration-token-delete-blocked',
        'method' => 'DELETE',
        'path' => '/api/v1/security/integration-tokens/'.$seed['ids']['cloudflare_token'],
        'headers' => $accept + $bearer($seed['tokens']['delete']),
    ],
    [
        'name' => 'integration-token-delete-other-team',
        'method' => 'DELETE',
        'path' => '/api/v1/security/integration-tokens/'.$seed['ids']['other_token'],
        'headers' => $accept + $bearer($seed['tokens']['delete']),
    ],
    [
        'name' => 'integration-token-delete',
        'method' => 'DELETE',
        'path' => '/api/v1/security/integration-tokens/'.$seed['ids']['deletable_token'],
        'headers' => $accept + $bearer($seed['tokens']['delete']),
    ],
    [
        'name' => 'integration-token-sync-zones-not-cloudflare',
        'method' => 'POST',
        'path' => '/api/v1/security/integration-tokens/'.$seed['ids']['doppler_token'].'/sync-zones',
        'headers' => $accept + $bearer($seed['tokens']['read_write']),
    ],
    [
        'name' => 'integration-token-sync-zones-other-team',
        'method' => 'POST',
        'path' => '/api/v1/security/integration-tokens/'.$seed['ids']['other_token'].'/sync-zones',
        'headers' => $accept + $bearer($seed['tokens']['read_write']),
    ],

    // Vulnerabilities.
    [
        'name' => 'vulnerabilities',
        'method' => 'GET',
        'path' => '/api/v1/vulnerabilities',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'vulnerabilities-no-token',
        'method' => 'GET',
        'path' => '/api/v1/vulnerabilities',
        'headers' => $accept,
    ],
    [
        'name' => 'vulnerabilities-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/vulnerabilities',
        'headers' => $accept + $bearer($seed['tokens']['write']),
    ],
    [
        'name' => 'vulnerabilities-filter-status',
        'method' => 'GET',
        'path' => '/api/v1/vulnerabilities',
        'query' => 'status=not_checked,ok',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'vulnerabilities-invalid-status',
        'method' => 'GET',
        'path' => '/api/v1/vulnerabilities',
        'query' => 'status=bogus',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'application-vulnerabilities',
        'method' => 'GET',
        'path' => '/api/v1/applications/'.$seed['ids']['application'].'/vulnerabilities',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'application-vulnerabilities-app-off',
        'method' => 'GET',
        'path' => '/api/v1/applications/'.$seed['ids']['quiet_application'].'/vulnerabilities',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'application-vulnerabilities-other-team',
        'method' => 'GET',
        'path' => '/api/v1/applications/'.$seed['ids']['other_application'].'/vulnerabilities',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'application-vulnerabilities-search',
        'method' => 'GET',
        'path' => '/api/v1/applications/'.$seed['ids']['application'].'/vulnerabilities',
        'query' => 'search=openssl&severity=critical,high',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'application-vulnerabilities-invalid-state',
        'method' => 'GET',
        'path' => '/api/v1/applications/'.$seed['ids']['application'].'/vulnerabilities',
        'query' => 'state=broken',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'application-vulnerabilities-invalid-per-page',
        'method' => 'GET',
        'path' => '/api/v1/applications/'.$seed['ids']['application'].'/vulnerabilities',
        'query' => 'per_page=0',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'service-vulnerabilities',
        'method' => 'GET',
        'path' => '/api/v1/services/'.$seed['ids']['service'].'/vulnerabilities',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'database-vulnerabilities',
        'method' => 'GET',
        'path' => '/api/v1/databases/'.$seed['ids']['database'].'/vulnerabilities',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'database-vulnerabilities-other-team',
        'method' => 'GET',
        'path' => '/api/v1/databases/'.$seed['ids']['other_database'].'/vulnerabilities',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
    [
        'name' => 'database-vulnerabilities-unknown',
        'method' => 'GET',
        'path' => '/api/v1/databases/'.$seed['ids']['unknown_uuid'].'/vulnerabilities',
        'headers' => $accept + $bearer($seed['tokens']['read']),
    ],
];
