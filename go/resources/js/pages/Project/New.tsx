import { Form } from '@inertiajs/react';
import { Box, Database, GitBranch, Layers, Search, Server as ServerIcon } from 'lucide-react';
import { useState, type ReactNode } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { Button, buttonVariants } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { cn } from '@/lib/utils';

import { U03Card, U03Field, U03PageHeader } from './parts';
import type {
    U03EnvironmentDetail,
    U03ProjectDetail,
    U03TypeCard,
    U03WizardDestination,
    U03WizardForm,
    U03WizardServer,
} from './types';

interface NewResourceProps {
    shell: Shell;
    project: U03ProjectDetail;
    environment: U03EnvironmentDetail;
    canCreate: boolean;
    step: 'type' | 'servers' | 'destinations' | 'form';
    type: string;
    typeLabel?: string;
    applications?: U03TypeCard[];
    databases?: U03TypeCard[];
    services?: U03TypeCard[];
    servers?: U03WizardServer[];
    buildServers?: U03WizardServer[];
    onlyBuildServerAvailable?: boolean;
    server?: U03WizardServer;
    destinations?: U03WizardDestination[];
    destination?: U03WizardDestination;
    form?: U03WizardForm;
}

export default function NewResource(props: NewResourceProps) {
    const { shell, project, environment, step } = props;
    const environmentHref = `/project/${project.uuid}/environment/${environment.uuid}`;
    const createHref = `${environmentHref}/new`;

    return (
        <AppShell
            shell={shell}
            title="New resource"
            breadcrumb={[
                { label: project.name, href: `/project/${project.uuid}` },
                { label: environment.name, href: environmentHref },
                { label: 'New resource', href: createHref },
            ]}
        >
            <U03PageHeader
                title={step === 'type' ? 'New resource' : (props.typeLabel ?? 'New resource')}
                summary={
                    step === 'type'
                        ? `Choose what to add to ${environment.name}.`
                        : `In ${project.name} / ${environment.name}.`
                }
                actions={
                    step === 'type' ? null : (
                        <a href={createHref} className={buttonVariants({ variant: 'outline', size: 'sm' })}>
                            Back
                        </a>
                    )
                }
            />

            {step === 'type' ? <TypeStep {...props} /> : null}
            {step === 'servers' ? <ServerStep {...props} /> : null}
            {step === 'destinations' ? <DestinationStep {...props} /> : null}
            {step === 'form' ? <FormStep {...props} /> : null}
        </AppShell>
    );
}

function TypeStep({
    applications = [],
    databases = [],
    services = [],
    canCreate,
    project,
    environment,
}: NewResourceProps) {
    const [search, setSearch] = useState('');
    const createHref = `/project/${project.uuid}/environment/${environment.uuid}/new`;
    const query = search.trim().toLowerCase();
    const matches = (card: U03TypeCard) =>
        query === '' || card.name.toLowerCase().includes(query) || card.description.toLowerCase().includes(query);
    const shownApplications = applications.filter(matches);
    const shownDatabases = databases.filter(matches);
    const shownServices = services.filter(matches);
    const empty = shownApplications.length === 0 && shownDatabases.length === 0 && shownServices.length === 0;

    return (
        <div className="flex flex-col gap-6">
            <U03Card title="Choose a resource" flush>
                <div className="flex flex-col gap-3 border-b p-4 sm:flex-row sm:items-center">
                    <div className="relative min-w-0 flex-1">
                        <Search
                            aria-hidden="true"
                            className="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2"
                        />
                        <Input
                            type="search"
                            value={search}
                            onChange={(event) => setSearch(event.target.value)}
                            placeholder="Search resources"
                            aria-label="Search resources"
                            className="h-8 pl-8 text-[12px]"
                        />
                    </div>
                </div>
            </U03Card>

            {empty ? (
                <div className="bg-card flex min-h-40 flex-col items-center justify-center rounded-xl border border-dashed p-6 text-center">
                    <Layers aria-hidden="true" className="text-muted-foreground mb-3 size-6" />
                    <p className="text-[13px] font-medium">No resources found</p>
                    <p className="text-muted-foreground mt-1 max-w-md text-[12px]">Try a different search.</p>
                </div>
            ) : null}

            {shownApplications.length > 0 ? (
                <U03Card title="Applications" flush>
                    <div className="divide-y">
                        {shownApplications.map((card) => (
                            <TypeRow
                                key={card.id}
                                card={card}
                                createHref={createHref}
                                icon={<GitBranch aria-hidden="true" className="size-4" />}
                                disabled={!canCreate}
                            />
                        ))}
                    </div>
                </U03Card>
            ) : null}

            {shownDatabases.length > 0 ? (
                <U03Card title="Databases" flush>
                    <div className="divide-y">
                        {shownDatabases.map((card) => (
                            <TypeRow
                                key={card.id}
                                card={card}
                                createHref={createHref}
                                icon={<Database aria-hidden="true" className="size-4" />}
                                disabled={!canCreate}
                            />
                        ))}
                    </div>
                </U03Card>
            ) : null}

            {shownServices.length > 0 ? (
                <U03Card title="One-click services and Compose" flush>
                    <div className="divide-y">
                        {shownServices.map((card) => (
                            <TypeRow
                                key={card.id}
                                card={card}
                                createHref={createHref}
                                icon={<Layers aria-hidden="true" className="size-4" />}
                                disabled={!canCreate}
                            />
                        ))}
                    </div>
                </U03Card>
            ) : null}
        </div>
    );
}

function TypeRow({
    card,
    icon,
    disabled,
    createHref,
}: {
    card: U03TypeCard;
    icon: ReactNode;
    disabled: boolean;
    createHref: string;
}) {
    return (
        <Form action={createHref} method="post" className="flex">
            <input type="hidden" name="type" value={card.id} />
            <button
                type="submit"
                aria-label={`Configure ${card.name}`}
                disabled={disabled}
                className="hover:bg-accent/40 flex min-h-14 w-full items-center gap-3 px-4 py-3 text-left transition-colors disabled:opacity-50"
            >
                <span className="bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-lg border">
                    {icon}
                </span>
                <span className="min-w-0 flex-1">
                    <span className="block truncate text-[13px] font-semibold">{card.name}</span>
                    <span className="text-muted-foreground mt-0.5 block truncate text-[11px]">{card.description}</span>
                </span>
                {card.experimental ? (
                    <span className="text-muted-foreground rounded-full border px-2 py-0.5 text-[10px] font-medium">
                        Beta
                    </span>
                ) : null}
                <span className="text-muted-foreground text-[11px] font-medium">Configure</span>
            </button>
        </Form>
    );
}

function ServerStep({
    project,
    environment,
    type,
    servers = [],
    buildServers = [],
    onlyBuildServerAvailable,
}: NewResourceProps) {
    const action = `/project/${project.uuid}/environment/${environment.uuid}/new/server`;

    return (
        <U03Card title="Select a server" description="Choose the machine that will host this resource." flush>
            {onlyBuildServerAvailable ? (
                <p className="bg-warning/10 text-warning m-4 rounded-lg border px-3 py-2 text-[12px]">
                    Only build servers are available. Add or reconfigure a server before continuing.
                </p>
            ) : null}
            <div className="divide-y">
                {servers.length === 0 ? (
                    <div className="p-6 text-center">
                        <p className="text-[13px] font-medium">No available servers</p>
                        <p className="text-muted-foreground mt-1 text-[12px]">
                            Validate a reachable server before creating this resource.
                        </p>
                    </div>
                ) : null}
                {servers.map((server) => (
                    <Form key={server.id} action={action} method="post">
                        <input type="hidden" name="type" value={type} />
                        <input type="hidden" name="server_id" value={server.id} />
                        <button
                            type="submit"
                            className="hover:bg-accent/40 flex min-h-14 w-full items-center gap-3 px-4 py-3 text-left transition-colors"
                        >
                            <span className="bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-lg border">
                                <ServerIcon aria-hidden="true" className="size-4" />
                            </span>
                            <span className="min-w-0 flex-1">
                                <span className="block truncate text-[13px] font-semibold">{server.name}</span>
                                <span className="text-muted-foreground block truncate text-[11px]">
                                    {server.description || server.host}
                                </span>
                            </span>
                            <span className="inline-flex items-center gap-1.5 text-[12px]">
                                <span aria-hidden="true" className="size-1.5 rounded-full bg-emerald-500" />
                                Usable
                            </span>
                        </button>
                    </Form>
                ))}
                {buildServers.map((server) => (
                    <div key={server.id} className="flex min-h-14 items-center gap-3 px-4 py-3 opacity-60">
                        <span className="bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-lg border">
                            <ServerIcon aria-hidden="true" className="size-4" />
                        </span>
                        <span className="min-w-0 flex-1">
                            <span className="block truncate text-[13px] font-semibold">{server.name}</span>
                            <span className="text-muted-foreground block text-[11px]">
                                Build-only servers cannot host resources.
                            </span>
                        </span>
                    </div>
                ))}
            </div>
        </U03Card>
    );
}

function DestinationStep({ project, environment, type, server, destinations = [] }: NewResourceProps) {
    const action = `/project/${project.uuid}/environment/${environment.uuid}/new/destination`;

    return (
        <U03Card
            title="Select a destination"
            description="Destinations separate resources by Docker network. Use the default one when unsure."
            flush
        >
            <div className="divide-y">
                {destinations.length === 0 ? (
                    <p className="text-muted-foreground p-6 text-[12px]">This server has no destination yet.</p>
                ) : null}
                {destinations.map((destination) => (
                    <Form key={destination.uuid} action={action} method="post">
                        <input type="hidden" name="type" value={type} />
                        <input type="hidden" name="server_id" value={server?.id ?? ''} />
                        <input type="hidden" name="destination" value={destination.uuid} />
                        <button
                            type="submit"
                            className="hover:bg-accent/40 flex min-h-14 w-full items-center gap-3 px-4 py-3 text-left transition-colors"
                        >
                            <span className="bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-lg border">
                                <Box aria-hidden="true" className="size-4" />
                            </span>
                            <span className="min-w-0 flex-1">
                                <span className="block truncate text-[13px] font-semibold">{destination.name}</span>
                                <span className="text-muted-foreground block truncate text-[11px]">
                                    {destination.swarm ? 'Docker Swarm destination' : `Network: ${destination.network}`}
                                </span>
                            </span>
                        </button>
                    </Form>
                ))}
            </div>
        </U03Card>
    );
}

function FormStep({ project, environment, type, typeLabel, server, destination, form }: NewResourceProps) {
    const action = `/project/${project.uuid}/environment/${environment.uuid}/new/store`;
    const isService = type === 'docker-compose-empty' || type.startsWith('one-click-service-');
    const isCompose = type === 'docker-compose-empty';
    const isDatabase =
        type === 'postgresql' ||
        type === 'mysql' ||
        type === 'mariadb' ||
        type === 'redis' ||
        type === 'keydb' ||
        type === 'dragonfly' ||
        type === 'mongodb' ||
        type === 'clickhouse' ||
        type === 'sqlite';

    return (
        <Form action={action} method="post" className="flex w-full max-w-3xl flex-col gap-4">
            <input type="hidden" name="type" value={type} />
            <input type="hidden" name="server_id" value={server?.id ?? ''} />
            <input type="hidden" name="destination" value={destination?.uuid ?? ''} />
            <U03Card
                title={typeLabel ?? 'New resource'}
                description={
                    server && destination ? `On ${server.name} / ${destination.name}.` : 'Configure the new resource.'
                }
                actions={
                    <Button type="submit">
                        {isService ? 'Create service' : isDatabase ? 'Create database' : 'Create application'}
                    </Button>
                }
            >
                <div className="flex flex-col gap-4">
                    {type === 'docker-image' ? (
                        <>
                            <U03Field
                                name="image_name"
                                label="Image name"
                                placeholder="nginx, ghcr.io/user/app:v1.2.3, or nginx:stable@sha256:…"
                                hint="Paste a complete image reference, or enter a name and use the optional fields below."
                                defaultValue={form?.imageName}
                                required
                                autoFocus
                            />
                            <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] sm:items-end">
                                <U03Field
                                    name="image_tag"
                                    label="Tag"
                                    placeholder="latest"
                                    defaultValue={form?.imageTag || 'latest'}
                                />
                                <div className="text-muted-foreground flex items-center justify-center pb-2 text-xs font-semibold">
                                    OR
                                </div>
                                <U03Field
                                    name="image_sha256"
                                    label="SHA256 digest"
                                    placeholder="59e02939b1bf39f16c93138a28727aec…"
                                    defaultValue={form?.imageSha256}
                                />
                            </div>
                        </>
                    ) : null}

                    {type === 'dockerfile' ? (
                        <div className="flex flex-col gap-1.5">
                            <Label htmlFor="dockerfile">Dockerfile</Label>
                            <textarea
                                id="dockerfile"
                                name="dockerfile"
                                required
                                defaultValue={form?.dockerfile}
                                rows={10}
                                className={cn(
                                    'border-input placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-ring/50 flex min-h-40 w-full rounded-md border bg-transparent px-3 py-2 font-mono text-[12px] shadow-xs transition-[color,box-shadow] outline-none focus-visible:ring-[3px]',
                                )}
                                placeholder={'FROM nginx\nEXPOSE 80\nCMD ["nginx", "-g", "daemon off;"]'}
                            />
                        </div>
                    ) : null}

                    {type === 'public' ? (
                        <>
                            <U03Field
                                name="repository_url"
                                label="Repository"
                                placeholder="https://github.com/owner/repository"
                                defaultValue={form?.repositoryUrl}
                                required
                                autoFocus
                            />
                            <div className="grid gap-4 sm:grid-cols-2">
                                <U03Field
                                    name="git_branch"
                                    label="Branch"
                                    defaultValue={form?.gitBranch || 'main'}
                                    required
                                />
                                <U03Field
                                    name="ports_exposes"
                                    label="Port"
                                    defaultValue={form?.portsExposes || '3000'}
                                />
                            </div>
                            <U03Field
                                name="build_pack"
                                label="Build pack"
                                defaultValue={form?.buildPack || 'railpack'}
                                hint="railpack, nixpacks, dockerfile, or static."
                            />
                        </>
                    ) : null}

                    {type === 'private-deploy-key' ? (
                        <>
                            <div className="flex flex-col gap-1.5">
                                <Label htmlFor="private_key_id">Deploy key</Label>
                                <select
                                    id="private_key_id"
                                    name="private_key_id"
                                    required
                                    defaultValue={form?.privateKeys?.[0]?.id ?? ''}
                                    className="border-input bg-background h-8 w-full rounded-lg border px-3 text-[13px]"
                                >
                                    {(form?.privateKeys ?? []).length === 0 ? <option value="">No private key yet</option> : null}
                                    {(form?.privateKeys ?? []).map((key) => (
                                        <option key={key.id} value={key.id}>
                                            {key.name}
                                        </option>
                                    ))}
                                </select>
                                <p className="text-muted-foreground text-[11px]">
                                    The SSH key Coolify clones this private repository with.
                                </p>
                            </div>
                            <U03Field
                                name="repository_url"
                                label="Repository"
                                placeholder="https://github.com/owner/private-repository"
                                defaultValue={form?.repositoryUrl}
                                required
                                autoFocus
                            />
                            <div className="grid gap-4 sm:grid-cols-2">
                                <U03Field name="git_branch" label="Branch" defaultValue={form?.gitBranch || 'main'} required />
                                <U03Field name="ports_exposes" label="Port" defaultValue={form?.portsExposes || '3000'} />
                                <U03Field
                                    name="build_pack"
                                    label="Build pack"
                                    defaultValue={form?.buildPack || 'railpack'}
                                    hint="railpack, nixpacks, static, or dockerfile."
                                />
                                <U03Field name="base_directory" label="Base directory" defaultValue="/" />
                            </div>
                        </>
                    ) : null}

                    {type === 'private-gh-app' || type === 'private-gitlab-app' || type === 'private-gitea-app' ? (
                        <>
                            <div className="flex flex-col gap-1.5">
                                <Label htmlFor="git_source_id">Git source</Label>
                                <select
                                    id="git_source_id"
                                    name="git_source_id"
                                    required
                                    defaultValue={form?.gitSources?.[0]?.id ?? ''}
                                    className="border-input bg-background h-8 w-full rounded-lg border px-3 text-[13px]"
                                >
                                    {(form?.gitSources ?? []).length === 0 ? <option value="">No Git App connected</option> : null}
                                    {(form?.gitSources ?? []).map((source) => (
                                        <option key={`${source.type}-${source.id}`} value={source.id}>
                                            {source.name} ({source.subtitle})
                                        </option>
                                    ))}
                                </select>
                                <p className="text-muted-foreground text-[11px]">
                                    Coolify clones the repository through this App and receives its webhooks.
                                </p>
                            </div>
                            <U03Field
                                name="repository_url"
                                label="Repository"
                                placeholder="owner/repository"
                                defaultValue={form?.repositoryUrl}
                                required
                                autoFocus
                            />
                            <div className="grid gap-4 sm:grid-cols-2">
                                <U03Field name="git_branch" label="Branch" defaultValue={form?.gitBranch || 'main'} required />
                                <U03Field name="ports_exposes" label="Port" defaultValue={form?.portsExposes || '3000'} />
                                <U03Field
                                    name="build_pack"
                                    label="Build pack"
                                    defaultValue={form?.buildPack || 'railpack'}
                                    hint="railpack, nixpacks, static, or dockerfile."
                                />
                                <U03Field name="base_directory" label="Base directory" defaultValue="/" />
                            </div>
                        </>
                    ) : null}

                    {isService ? (
                        <>
                            <U03Field
                                name="name"
                                label="Name"
                                placeholder="Optional, generated from the service type"
                                defaultValue={form?.name}
                            />
                            <U03Field
                                name="description"
                                label="Description"
                                placeholder="Optional"
                                defaultValue={form?.description}
                            />
                            {isCompose ? (
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="docker_compose_raw">Docker Compose file</Label>
                                    <textarea
                                        id="docker_compose_raw"
                                        name="docker_compose_raw"
                                        required
                                        defaultValue={form?.dockerComposeRaw}
                                        rows={14}
                                        spellCheck={false}
                                        className={cn(
                                            'border-input placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-ring/50 flex min-h-56 w-full rounded-md border bg-transparent px-3 py-2 font-mono text-[12px] shadow-xs transition-[color,box-shadow] outline-none focus-visible:ring-[3px]',
                                        )}
                                        placeholder={
                                            'services:\n  web:\n    image: nginx:alpine\n    environment:\n      - SERVICE_FQDN_WEB_80\n'
                                        }
                                    />
                                </div>
                            ) : null}
                        </>
                    ) : null}

                    {!isService && type !== 'docker-image' && type !== 'dockerfile' && type !== 'public' && type !== 'private-deploy-key' && type !== 'private-gh-app' && type !== 'private-gitlab-app' && type !== 'private-gitea-app' ? (
                        <>
                            <U03Field
                                name="name"
                                label="Name"
                                placeholder="Optional, generated from the uuid"
                                defaultValue={form?.name}
                            />
                            <U03Field
                                name="image"
                                label="Image"
                                placeholder="Optional, the default image of the engine"
                                defaultValue={form?.image}
                            />
                        </>
                    ) : null}
                </div>
            </U03Card>
        </Form>
    );
}
