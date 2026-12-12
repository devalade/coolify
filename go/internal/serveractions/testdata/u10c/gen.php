<?php
// Generates the PHP goldens of U-10c from the real models:
//   php gen.php scenarios.json <out-dir>
// It boots the Laravel app of the main checkout (the sources are the same as the worktree) and
// calls Server::maintenanceTraefikConfiguration() and Server::caddyBaseCaddyfile() with
// models that carry the values of scenarios.json.
require '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';
$app = require '/Users/macuser/Works/opensource/coollabsio/coolify/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

use App\Models\Application;
use App\Models\ApplicationSetting;
use App\Models\Server;
use App\Models\Service;

class FakeService extends Service
{
    public array $fakeDomains = [];

    public function maintenanceDomains(): Illuminate\Support\Collection
    {
        return collect($this->fakeDomains);
    }
}

function buildResource(array $spec)
{
    if ($spec['kind'] === 'service') {
        $service = new FakeService;
        $service->uuid = $spec['uuid'];
        $service->maintenance_page = $spec['maintenance_page'] ?? null;
        $service->fakeDomains = $spec['domains'];

        return $service;
    }
    $application = new Application;
    $application->uuid = $spec['uuid'];
    $application->build_pack = $spec['build_pack'];
    $application->fqdn = $spec['fqdn'] ?? null;
    $application->docker_compose_domains = $spec['docker_compose_domains'] ?? null;
    $labels = $spec['custom_labels'] ?? null;
    if ($labels !== null && ($spec['custom_labels_base64'] ?? false)) {
        $labels = base64_encode($labels);
    }
    $application->custom_labels = $labels;
    $application->maintenance_page = $spec['maintenance_page'] ?? null;
    $settings = new ApplicationSetting;
    $settings->is_force_https_enabled = $spec['force_https'] ?? false;
    $settings->is_container_label_readonly_enabled = $spec['readonly_labels'] ?? true;
    $application->setRelation('settings', $settings);

    return $application;
}

$spec = json_decode(file_get_contents($argv[1]), true);
$out = $argv[2];
$server = new Server;
foreach ($spec['scenarios'] as $scenario) {
    $resources = collect($scenario['resources'])->map(fn ($resource) => buildResource($resource));
    $traefik = $server->maintenanceTraefikConfiguration($resources);
    file_put_contents("$out/{$scenario['name']}.traefik.yaml", $traefik ?? '__NULL__');
    file_put_contents("$out/{$scenario['name']}.Caddyfile", $server->caddyBaseCaddyfile($resources));
}
file_put_contents("$out/maintenance-page.html", view('proxy.maintenance-page')->render());
