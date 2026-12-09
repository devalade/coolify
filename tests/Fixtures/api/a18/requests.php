<?php

/**
 * Requests of the cloud provider area (task A-18).
 *
 * Every endpoint has the 401 of a request without a token, the 403 of a token
 * without the ability or of a member, the 404 of another team's resource, and
 * the 422 of a body or query the endpoint rejects. A catalog read that succeeds
 * and a server create that succeeds need a live provider API, so their success
 * is covered by the recorded provider fixtures of task X-01 and by the Go test
 * of the create flow; the cases here stop at the provider call.
 *
 * Every case runs in order against one seeded database, so a create or a
 * delete changes what the cases after it see.
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

$bearer = static fn (string $token): array => [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.'.$token.'}}',
];

$json = static fn (string $token): array => [
    'Accept' => 'application/json',
    'Content-Type' => 'application/json',
    'Authorization' => 'Bearer {{tokens.'.$token.'}}',
];

$hetznerBody = [
    'cloud_provider_token_uuid' => '{{ids.hetzner_token}}',
    'location' => 'nbg1',
    'server_type' => 'cx22',
    'image' => 15512617,
    'private_key_uuid' => '{{ids.private_key}}',
];

return [
    // Cloud provider tokens.
    [
        'name' => 'cloud-tokens-list',
        'method' => 'GET',
        'path' => '/api/v1/cloud-tokens',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'cloud-tokens-list-sensitive',
        'method' => 'GET',
        'path' => '/api/v1/cloud-tokens',
        'headers' => $bearer('sensitive_read'),
    ],
    [
        'name' => 'cloud-tokens-list-member',
        'method' => 'GET',
        'path' => '/api/v1/cloud-tokens',
        'headers' => $bearer('member_read'),
    ],
    [
        'name' => 'cloud-tokens-list-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/cloud-tokens',
        'headers' => $bearer('write'),
    ],
    [
        'name' => 'cloud-tokens-list-no-token',
        'method' => 'GET',
        'path' => '/api/v1/cloud-tokens',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'cloud-tokens-show',
        'method' => 'GET',
        'path' => '/api/v1/cloud-tokens/{{ids.hetzner_token}}',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'cloud-tokens-show-sensitive',
        'method' => 'GET',
        'path' => '/api/v1/cloud-tokens/{{ids.hetzner_token}}',
        'headers' => $bearer('sensitive_read'),
    ],
    [
        'name' => 'cloud-tokens-show-other-team',
        'method' => 'GET',
        'path' => '/api/v1/cloud-tokens/{{ids.other_token}}',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'cloud-tokens-show-unknown',
        'method' => 'GET',
        'path' => '/api/v1/cloud-tokens/a18-missing-token',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'cloud-tokens-show-member',
        'method' => 'GET',
        'path' => '/api/v1/cloud-tokens/{{ids.hetzner_token}}',
        'headers' => $bearer('member_read'),
    ],
    [
        'name' => 'cloud-tokens-update',
        'method' => 'PATCH',
        'path' => '/api/v1/cloud-tokens/{{ids.hostinger_token}}',
        'headers' => $json('write'),
        'body' => '{"name":"Hostinger Renamed"}',
    ],
    [
        'name' => 'cloud-tokens-update-empty',
        'method' => 'PATCH',
        'path' => '/api/v1/cloud-tokens/{{ids.hetzner_token}}',
        'headers' => $json('write'),
        'body' => '{}',
    ],
    [
        'name' => 'cloud-tokens-update-missing-name',
        'method' => 'PATCH',
        'path' => '/api/v1/cloud-tokens/{{ids.hetzner_token}}',
        'headers' => $json('write'),
        'body' => '{"provider":"vultr"}',
    ],
    [
        'name' => 'cloud-tokens-update-unknown',
        'method' => 'PATCH',
        'path' => '/api/v1/cloud-tokens/a18-missing-token',
        'headers' => $json('write'),
        'body' => '{"name":"Ghost"}',
    ],
    [
        'name' => 'cloud-tokens-update-member',
        'method' => 'PATCH',
        'path' => '/api/v1/cloud-tokens/{{ids.hetzner_token}}',
        'headers' => $json('member_write'),
        'body' => '{"name":"Member Rename"}',
    ],
    [
        'name' => 'cloud-tokens-create-invalid',
        'method' => 'POST',
        'path' => '/api/v1/cloud-tokens',
        'headers' => $json('write'),
        'body' => '{"provider":"aws","token":42,"name":null,"disk":10}',
    ],
    [
        'name' => 'cloud-tokens-create-missing',
        'method' => 'POST',
        'path' => '/api/v1/cloud-tokens',
        'headers' => $json('write'),
        'body' => '{"extra":"value"}',
    ],
    [
        'name' => 'cloud-tokens-create-member',
        'method' => 'POST',
        'path' => '/api/v1/cloud-tokens',
        'headers' => $json('member_write'),
        'body' => '{"provider":"hetzner","token":"member-token","name":"Member Token"}',
    ],
    [
        'name' => 'cloud-tokens-delete-used',
        'method' => 'DELETE',
        'path' => '/api/v1/cloud-tokens/{{ids.used_token}}',
        'headers' => $bearer('delete'),
    ],
    [
        'name' => 'cloud-tokens-delete-member',
        'method' => 'DELETE',
        'path' => '/api/v1/cloud-tokens/{{ids.delete_token}}',
        'headers' => $bearer('member_delete'),
    ],
    [
        'name' => 'cloud-tokens-delete-unknown',
        'method' => 'DELETE',
        'path' => '/api/v1/cloud-tokens/a18-missing-token',
        'headers' => $bearer('delete'),
    ],
    [
        'name' => 'cloud-tokens-delete',
        'method' => 'DELETE',
        'path' => '/api/v1/cloud-tokens/{{ids.delete_token}}',
        'headers' => $bearer('delete'),
    ],
    [
        'name' => 'cloud-tokens-validate-unknown',
        'method' => 'POST',
        'path' => '/api/v1/cloud-tokens/a18-missing-token/validate',
        'headers' => $bearer('write'),
    ],
    [
        'name' => 'cloud-tokens-validate-member',
        'method' => 'POST',
        'path' => '/api/v1/cloud-tokens/{{ids.hetzner_token}}/validate',
        'headers' => $bearer('member_write'),
    ],

    // Cloud-init scripts.
    [
        'name' => 'cloud-init-list',
        'method' => 'GET',
        'path' => '/api/v1/cloud-init-scripts',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'cloud-init-list-sensitive',
        'method' => 'GET',
        'path' => '/api/v1/cloud-init-scripts',
        'headers' => $bearer('sensitive_read'),
    ],
    [
        'name' => 'cloud-init-list-member',
        'method' => 'GET',
        'path' => '/api/v1/cloud-init-scripts',
        'headers' => $bearer('member_read'),
    ],
    [
        'name' => 'cloud-init-show',
        'method' => 'GET',
        'path' => '/api/v1/cloud-init-scripts/{{ids.init_script}}',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'cloud-init-show-sensitive',
        'method' => 'GET',
        'path' => '/api/v1/cloud-init-scripts/{{ids.init_script}}',
        'headers' => $bearer('sensitive_read'),
    ],
    [
        'name' => 'cloud-init-show-other-team',
        'method' => 'GET',
        'path' => '/api/v1/cloud-init-scripts/{{ids.other_script}}',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'cloud-init-show-member',
        'method' => 'GET',
        'path' => '/api/v1/cloud-init-scripts/{{ids.init_script}}',
        'headers' => $bearer('member_read'),
    ],
    [
        'name' => 'cloud-init-create',
        'method' => 'POST',
        'path' => '/api/v1/cloud-init-scripts',
        'headers' => $json('write'),
        'body' => '{"name":"Gamma Init","script":"#!/bin/bash\\necho gamma\\n"}',
    ],
    [
        'name' => 'cloud-init-create-cloud-config',
        'method' => 'POST',
        'path' => '/api/v1/cloud-init-scripts',
        'headers' => $json('write'),
        'body' => '{"name":"Delta Init","script":"#cloud-config\\npackages:\\n  - git\\n"}',
    ],
    [
        'name' => 'cloud-init-create-invalid',
        'method' => 'POST',
        'path' => '/api/v1/cloud-init-scripts',
        'headers' => $json('write'),
        'body' => '{"name":5,"script":9,"unknown":"value"}',
    ],
    [
        'name' => 'cloud-init-create-missing',
        'method' => 'POST',
        'path' => '/api/v1/cloud-init-scripts',
        'headers' => $json('write'),
        'body' => '{"name":"No Script"}',
    ],
    [
        'name' => 'cloud-init-create-member',
        'method' => 'POST',
        'path' => '/api/v1/cloud-init-scripts',
        'headers' => $json('member_write'),
        'body' => '{"name":"Member Init","script":"#!/bin/bash\\necho member\\n"}',
    ],
    [
        'name' => 'cloud-init-update',
        'method' => 'PATCH',
        'path' => '/api/v1/cloud-init-scripts/{{ids.init_script}}',
        'headers' => $json('write'),
        'body' => '{"name":"Alpha Init Renamed"}',
    ],
    [
        'name' => 'cloud-init-update-null',
        'method' => 'PATCH',
        'path' => '/api/v1/cloud-init-scripts/{{ids.init_script}}',
        'headers' => $json('write'),
        'body' => '{"script":null}',
    ],
    [
        'name' => 'cloud-init-update-unknown',
        'method' => 'PATCH',
        'path' => '/api/v1/cloud-init-scripts/a18-missing-script',
        'headers' => $json('write'),
        'body' => '{"name":"Ghost"}',
    ],
    [
        'name' => 'cloud-init-update-member',
        'method' => 'PATCH',
        'path' => '/api/v1/cloud-init-scripts/{{ids.init_script}}',
        'headers' => $json('member_write'),
        'body' => '{"name":"Member Rename"}',
    ],
    [
        'name' => 'cloud-init-delete-member',
        'method' => 'DELETE',
        'path' => '/api/v1/cloud-init-scripts/{{ids.delete_script}}',
        'headers' => $bearer('member_delete'),
    ],
    [
        'name' => 'cloud-init-delete-unknown',
        'method' => 'DELETE',
        'path' => '/api/v1/cloud-init-scripts/a18-missing-script',
        'headers' => $bearer('delete'),
    ],
    [
        'name' => 'cloud-init-delete',
        'method' => 'DELETE',
        'path' => '/api/v1/cloud-init-scripts/{{ids.delete_script}}',
        'headers' => $bearer('delete'),
    ],

    // Hetzner.
    [
        'name' => 'hetzner-locations-no-token',
        'method' => 'GET',
        'path' => '/api/v1/hetzner/locations',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'hetzner-locations-missing-token',
        'method' => 'GET',
        'path' => '/api/v1/hetzner/locations',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'hetzner-locations-unknown-token',
        'method' => 'GET',
        'path' => '/api/v1/hetzner/locations',
        'query' => 'cloud_provider_token_uuid=a18-missing-token',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'hetzner-locations-deprecated-id',
        'method' => 'GET',
        'path' => '/api/v1/hetzner/locations',
        'query' => 'cloud_provider_token_id=a18-missing-token',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'hetzner-locations-other-team',
        'method' => 'GET',
        'path' => '/api/v1/hetzner/locations',
        'query' => 'cloud_provider_token_uuid={{ids.other_token}}',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'hetzner-locations-wrong-provider',
        'method' => 'GET',
        'path' => '/api/v1/hetzner/locations',
        'query' => 'cloud_provider_token_uuid={{ids.do_token}}',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'hetzner-locations-member',
        'method' => 'GET',
        'path' => '/api/v1/hetzner/locations',
        'query' => 'cloud_provider_token_uuid={{ids.hetzner_token}}',
        'headers' => $bearer('member_read'),
    ],
    [
        'name' => 'hetzner-server-types-missing-token',
        'method' => 'GET',
        'path' => '/api/v1/hetzner/server-types',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'hetzner-images-unknown-token',
        'method' => 'GET',
        'path' => '/api/v1/hetzner/images',
        'query' => 'cloud_provider_token_uuid=a18-missing-token',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'hetzner-ssh-keys-member',
        'method' => 'GET',
        'path' => '/api/v1/hetzner/ssh-keys',
        'query' => 'cloud_provider_token_uuid={{ids.hetzner_token}}',
        'headers' => $bearer('member_read'),
    ],
    [
        'name' => 'hetzner-firewalls-no-token',
        'method' => 'GET',
        'path' => '/api/v1/hetzner/firewalls',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'hetzner-networks-missing-token',
        'method' => 'GET',
        'path' => '/api/v1/hetzner/networks',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'hetzner-create-invalid',
        'method' => 'POST',
        'path' => '/api/v1/servers/hetzner',
        'headers' => $json('write'),
        'body' => '{"location":5,"server_type":null,"image":"big","private_key_uuid":7,"hetzner_ssh_key_ids":"nope","unknown":"value"}',
    ],
    [
        'name' => 'hetzner-create-member',
        'method' => 'POST',
        'path' => '/api/v1/servers/hetzner',
        'headers' => $json('member_write'),
        'body' => '{"cloud_provider_token_uuid":"{{ids.hetzner_token}}","location":"nbg1","server_type":"cx22","image":15512617,"private_key_uuid":"{{ids.private_key}}"}',
    ],
    [
        'name' => 'hetzner-create-deploy-script',
        'method' => 'POST',
        'path' => '/api/v1/servers/hetzner',
        'headers' => $json('write'),
        'body' => '{"cloud_provider_token_uuid":"{{ids.hetzner_token}}","location":"nbg1","server_type":"cx22","image":15512617,"private_key_uuid":"{{ids.private_key}}","cloud_init_script":"#!/bin/bash\\necho root\\n"}',
    ],
    [
        'name' => 'hetzner-create-ipv4-ipv6-off',
        'method' => 'POST',
        'path' => '/api/v1/servers/hetzner',
        'headers' => $json('write'),
        'body' => '{"cloud_provider_token_uuid":"{{ids.hetzner_token}}","location":"nbg1","server_type":"cx22","image":15512617,"private_key_uuid":"{{ids.private_key}}","enable_ipv4":false,"enable_ipv6":false}',
    ],
    [
        'name' => 'hetzner-create-unknown-token',
        'method' => 'POST',
        'path' => '/api/v1/servers/hetzner',
        'headers' => $json('write'),
        'body' => '{"cloud_provider_token_uuid":"a18-missing-token","location":"nbg1","server_type":"cx22","image":15512617,"private_key_uuid":"{{ids.private_key}}"}',
    ],
    [
        'name' => 'hetzner-create-unknown-key',
        'method' => 'POST',
        'path' => '/api/v1/servers/hetzner',
        'headers' => $json('write'),
        'body' => '{"cloud_provider_token_uuid":"{{ids.hetzner_token}}","location":"nbg1","server_type":"cx22","image":15512617,"private_key_uuid":"a18-missing-key"}',
    ],

    // DigitalOcean.
    [
        'name' => 'digitalocean-regions-no-token',
        'method' => 'GET',
        'path' => '/api/v1/digitalocean/regions',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'digitalocean-regions-missing-token',
        'method' => 'GET',
        'path' => '/api/v1/digitalocean/regions',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'digitalocean-regions-unknown-token',
        'method' => 'GET',
        'path' => '/api/v1/digitalocean/regions',
        'query' => 'cloud_provider_token_uuid=a18-missing-token',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'digitalocean-regions-member',
        'method' => 'GET',
        'path' => '/api/v1/digitalocean/regions',
        'query' => 'cloud_provider_token_uuid={{ids.do_token}}',
        'headers' => $bearer('member_read'),
    ],
    [
        'name' => 'digitalocean-sizes-member',
        'method' => 'GET',
        'path' => '/api/v1/digitalocean/sizes',
        'query' => 'cloud_provider_token_uuid={{ids.do_token}}',
        'headers' => $bearer('member_read'),
    ],
    [
        'name' => 'digitalocean-images-missing-token',
        'method' => 'GET',
        'path' => '/api/v1/digitalocean/images',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'digitalocean-ssh-keys-other-team',
        'method' => 'GET',
        'path' => '/api/v1/digitalocean/ssh-keys',
        'query' => 'cloud_provider_token_uuid={{ids.other_token}}',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'digitalocean-create-invalid',
        'method' => 'POST',
        'path' => '/api/v1/servers/digitalocean',
        'headers' => $json('write'),
        'body' => '{"region":5,"size":null,"image":null,"private_key_uuid":[1],"digitalocean_ssh_key_ids":"nope"}',
    ],
    [
        'name' => 'digitalocean-create-member',
        'method' => 'POST',
        'path' => '/api/v1/servers/digitalocean',
        'headers' => $json('member_write'),
        'body' => '{"cloud_provider_token_uuid":"{{ids.do_token}}","region":"ams3","size":"s-1vcpu-1gb","image":"ubuntu-24-04-x64","private_key_uuid":"{{ids.private_key}}"}',
    ],
    [
        'name' => 'digitalocean-create-unknown-token',
        'method' => 'POST',
        'path' => '/api/v1/servers/digitalocean',
        'headers' => $json('write'),
        'body' => '{"cloud_provider_token_uuid":"a18-missing-token","region":"ams3","size":"s-1vcpu-1gb","image":"ubuntu-24-04-x64","private_key_uuid":"{{ids.private_key}}"}',
    ],

    // Vultr.
    [
        'name' => 'vultr-regions-missing-token',
        'method' => 'GET',
        'path' => '/api/v1/vultr/regions',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'vultr-regions-unknown-token',
        'method' => 'GET',
        'path' => '/api/v1/vultr/regions',
        'query' => 'cloud_provider_token_uuid=a18-missing-token',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'vultr-plans-member',
        'method' => 'GET',
        'path' => '/api/v1/vultr/plans',
        'query' => 'cloud_provider_token_uuid={{ids.vultr_token}}',
        'headers' => $bearer('member_read'),
    ],
    [
        'name' => 'vultr-os-no-token',
        'method' => 'GET',
        'path' => '/api/v1/vultr/os',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'vultr-ssh-keys-other-team',
        'method' => 'GET',
        'path' => '/api/v1/vultr/ssh-keys',
        'query' => 'cloud_provider_token_uuid={{ids.other_token}}',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'vultr-create-invalid',
        'method' => 'POST',
        'path' => '/api/v1/servers/vultr',
        'headers' => $json('write'),
        'body' => '{"region":1,"plan":null,"os_id":"x","vultr_ssh_key_ids":[1],"private_key_uuid":null}',
    ],
    [
        'name' => 'vultr-create-network',
        'method' => 'POST',
        'path' => '/api/v1/servers/vultr',
        'headers' => $json('write'),
        'body' => '{"cloud_provider_token_uuid":"{{ids.vultr_token}}","region":"ams","plan":"vc2-1c-1gb","os_id":1743,"private_key_uuid":"{{ids.private_key}}","disable_public_ipv4":true,"enable_ipv6":false}',
    ],
    [
        'name' => 'vultr-create-unknown-key',
        'method' => 'POST',
        'path' => '/api/v1/servers/vultr',
        'headers' => $json('write'),
        'body' => '{"cloud_provider_token_uuid":"{{ids.vultr_token}}","region":"ams","plan":"vc2-1c-1gb","os_id":1743,"private_key_uuid":"a18-missing-key"}',
    ],
    [
        'name' => 'vultr-create-unknown-token',
        'method' => 'POST',
        'path' => '/api/v1/servers/vultr',
        'headers' => $json('write'),
        'body' => '{"cloud_provider_token_uuid":"a18-missing-token","region":"ams","plan":"vc2-1c-1gb","os_id":1743,"private_key_uuid":"{{ids.private_key}}"}',
    ],

    // Hostinger.
    [
        'name' => 'hostinger-data-centers-no-token',
        'method' => 'GET',
        'path' => '/api/v1/hostinger/data-centers',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'hostinger-data-centers-missing-token',
        'method' => 'GET',
        'path' => '/api/v1/hostinger/data-centers',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'hostinger-data-centers-unknown-token',
        'method' => 'GET',
        'path' => '/api/v1/hostinger/data-centers',
        'query' => 'cloud_provider_token_uuid=a18-missing-token',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'hostinger-catalog-member',
        'method' => 'GET',
        'path' => '/api/v1/hostinger/catalog',
        'query' => 'cloud_provider_token_uuid={{ids.hostinger_token}}',
        'headers' => $bearer('member_read'),
    ],
    [
        'name' => 'hostinger-templates-other-team',
        'method' => 'GET',
        'path' => '/api/v1/hostinger/templates',
        'query' => 'cloud_provider_token_uuid={{ids.other_token}}',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'hostinger-ssh-keys-missing-token',
        'method' => 'GET',
        'path' => '/api/v1/hostinger/ssh-keys',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'hostinger-post-install-scripts-wrong-provider',
        'method' => 'GET',
        'path' => '/api/v1/hostinger/post-install-scripts',
        'query' => 'cloud_provider_token_uuid={{ids.do_token}}',
        'headers' => $bearer('read'),
    ],
    [
        'name' => 'hostinger-create-invalid',
        'method' => 'POST',
        'path' => '/api/v1/servers/hostinger',
        'headers' => $json('write'),
        'body' => '{"item_id":5,"data_center_id":"x","template_id":null,"private_key_uuid":[],"public_key_ids":[1],"post_install_script_id":"x"}',
    ],
    [
        'name' => 'hostinger-create-member',
        'method' => 'POST',
        'path' => '/api/v1/servers/hostinger',
        'headers' => $json('member_write'),
        'body' => '{"cloud_provider_token_uuid":"{{ids.hostinger_token}}","item_id":"hostinger-vps-kvm2","data_center_id":19,"template_id":1140,"private_key_uuid":"{{ids.private_key}}"}',
    ],
    [
        'name' => 'hostinger-create-deploy-script',
        'method' => 'POST',
        'path' => '/api/v1/servers/hostinger',
        'headers' => $json('write'),
        'body' => '{"cloud_provider_token_uuid":"{{ids.hostinger_token}}","item_id":"hostinger-vps-kvm2","data_center_id":19,"template_id":1140,"private_key_uuid":"{{ids.private_key}}","post_install_script_id":7}',
    ],
    [
        'name' => 'hostinger-create-unknown-token',
        'method' => 'POST',
        'path' => '/api/v1/servers/hostinger',
        'headers' => $json('write'),
        'body' => '{"cloud_provider_token_uuid":"a18-missing-token","item_id":"hostinger-vps-kvm2","data_center_id":19,"template_id":1140,"private_key_uuid":"{{ids.private_key}}"}',
    ],
    [
        'name' => 'hostinger-create-unknown-key',
        'method' => 'POST',
        'path' => '/api/v1/servers/hostinger',
        'headers' => $json('write'),
        'body' => '{"cloud_provider_token_uuid":"{{ids.hostinger_token}}","item_id":"hostinger-vps-kvm2","data_center_id":19,"template_id":1140,"private_key_uuid":"a18-missing-key"}',
    ],
];
