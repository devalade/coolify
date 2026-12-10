import { Form, Link } from '@inertiajs/react';
import { ArrowLeft, Play, RotateCw, Square } from 'lucide-react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';

import { DatabaseNav, U06Card, U06FieldInput, U06InitScripts, U06Select } from './parts';
import type {
    U06Access,
    U06Container,
    U06Database,
    U06Environment,
    U06Field,
    U06InitScript,
    U06Project,
} from './types';

interface DatabaseShowProps {
    shell: Shell;
    project: U06Project;
    environment: U06Environment;
    database: U06Database;
    details: U06Field[];
    credentials: U06Field[];
    initialization: U06Field[];
    configuration: U06Field | null;
    initScripts: U06InitScript[];
    hasInitScripts: boolean;
    access: U06Access;
    container: U06Container;
    canUpdate: boolean;
    canDeploy: boolean;
}

export default function DatabaseShow({
    shell,
    project,
    environment,
    database,
    details,
    credentials,
    initialization,
    configuration,
    initScripts,
    hasInitScripts,
    access,
    container,
    canUpdate,
    canDeploy,
}: DatabaseShowProps) {
    const base = `/project/${project.uuid}/environment/${environment.uuid}/database/${database.uuid}`;
    const environmentHref = `/project/${project.uuid}/environment/${environment.uuid}`;

    return (
        <AppShell
            shell={shell}
            title={database.name}
            breadcrumb={[
                { label: project.name, href: `/project/${project.uuid}` },
                { label: environment.name, href: environmentHref },
                { label: database.name, href: base },
            ]}
        >
            <div className="flex min-w-0 flex-col gap-5">
                <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0">
                        <Link
                            href={environmentHref}
                            className="text-muted-foreground hover:text-foreground inline-flex items-center gap-1.5 text-[12px]"
                        >
                            <ArrowLeft aria-hidden="true" className="size-3.5" />
                            {environment.name}
                        </Link>
                        <div className="mt-1 flex min-w-0 flex-wrap items-center gap-2">
                            <h1 className="truncate text-2xl leading-7 font-semibold tracking-tight">
                                {database.name}
                            </h1>
                            <span className="text-muted-foreground inline-flex items-center gap-1.5 text-[12px]">
                                <span
                                    aria-hidden="true"
                                    className={cn('size-1.5 rounded-full', statusDot(database.statusType))}
                                />
                                {database.status}
                            </span>
                            <span className="text-muted-foreground text-[11px]">
                                {database.typeLabel}
                                {database.serverName ? ` on ${database.serverName}` : ''}
                            </span>
                        </div>
                    </div>

                    {canDeploy ? (
                        <div className="flex flex-wrap items-center gap-2">
                            {database.canStart ? (
                                <Form action={`${base}/start`} method="post">
                                    {({ processing }) => (
                                        <Button type="submit" disabled={processing}>
                                            <Play aria-hidden="true" className="size-3.5" />
                                            Start
                                        </Button>
                                    )}
                                </Form>
                            ) : (
                                <>
                                    <Form action={`${base}/restart`} method="post">
                                        {({ processing }) => (
                                            <Button type="submit" variant="outline" disabled={processing}>
                                                <RotateCw aria-hidden="true" className="size-3.5" />
                                                Restart
                                            </Button>
                                        )}
                                    </Form>
                                    <Form action={`${base}/stop`} method="post">
                                        {({ processing }) => (
                                            <Button type="submit" variant="outline" disabled={processing}>
                                                <Square aria-hidden="true" className="size-3.5" />
                                                Stop
                                            </Button>
                                        )}
                                    </Form>
                                </>
                            )}
                        </div>
                    ) : null}
                </div>

                <div className="grid min-w-0 gap-6 xl:grid-cols-[190px_minmax(0,1fr)]">
                    <DatabaseNav base={base} type={database.type} active="general" />

                    <div className="flex min-w-0 flex-col gap-5">
                        <Form action={base} method="post" className="flex flex-col gap-5">
                            {({ errors, processing }) => (
                                <>
                                    <U06Card
                                        title="Database details"
                                        description={`Manage the identity, container image, and credentials of this ${database.typeLabel} database.`}
                                    >
                                        <div className="grid gap-4 lg:grid-cols-2">
                                            {details.map((field) => (
                                                <div
                                                    key={field.name}
                                                    className={field.name === 'image' ? 'lg:col-span-2' : undefined}
                                                >
                                                    <U06FieldInput field={field} error={errors[field.name]} />
                                                </div>
                                            ))}
                                        </div>
                                        {credentials.length > 0 ? (
                                            <div className="border-t pt-4">
                                                <h3 className="text-[12px] font-semibold">Credentials</h3>
                                                <p className="text-muted-foreground mt-0.5 text-[11px]">
                                                    Keep these values aligned with the credentials configured inside{' '}
                                                    {database.typeLabel}.
                                                </p>
                                                <div className="mt-3 grid gap-4 lg:grid-cols-2">
                                                    {credentials.map((field) => (
                                                        <U06FieldInput
                                                            key={field.name}
                                                            field={field}
                                                            error={errors[field.name]}
                                                        />
                                                    ))}
                                                </div>
                                            </div>
                                        ) : null}
                                        {initialization.length > 0 ? (
                                            <div className="border-t pt-4">
                                                <h3 className="text-[12px] font-semibold">Initialization</h3>
                                                <p className="text-muted-foreground mt-0.5 text-[11px]">
                                                    Used on the first start, when the engine creates its data directory.
                                                </p>
                                                <div className="mt-3 grid gap-4 lg:grid-cols-2">
                                                    {initialization.map((field) => (
                                                        <U06FieldInput
                                                            key={field.name}
                                                            field={field}
                                                            error={errors[field.name]}
                                                        />
                                                    ))}
                                                </div>
                                            </div>
                                        ) : null}
                                    </U06Card>

                                    {access.hasAccess ? (
                                        <U06Card
                                            title="Access"
                                            description="How applications and clients connect to this database, and whether it is reachable from the internet."
                                        >
                                            <div className="flex flex-col gap-3">
                                                <h3 className="text-[12px] font-semibold">Connection</h3>
                                                {access.internalUrl ? (
                                                    <div className="flex flex-col gap-1">
                                                        <span className="text-muted-foreground text-[11px] font-medium">
                                                            Internal URL
                                                        </span>
                                                        <code className="bg-muted overflow-x-auto rounded-lg border px-2.5 py-1.5 font-mono text-[11px]">
                                                            {access.internalUrl}
                                                        </code>
                                                    </div>
                                                ) : null}
                                                {access.publicUrl ? (
                                                    <div className="flex flex-col gap-1">
                                                        <span className="text-muted-foreground text-[11px] font-medium">
                                                            Public URL
                                                        </span>
                                                        <code className="bg-muted overflow-x-auto rounded-lg border px-2.5 py-1.5 font-mono text-[11px]">
                                                            {access.publicUrl}
                                                        </code>
                                                    </div>
                                                ) : null}
                                            </div>
                                            <div className="grid gap-4 border-t pt-4 lg:grid-cols-2">
                                                <U06Select
                                                    name="is_public"
                                                    label="Access"
                                                    value={access.isPublic ? '1' : ''}
                                                    disabled={!canUpdate}
                                                    options={[
                                                        { value: '', label: 'Private' },
                                                        { value: '1', label: 'Public through TCP proxy' },
                                                    ]}
                                                />
                                                <U06FieldInput
                                                    field={{
                                                        name: 'public_port',
                                                        label: 'Public port',
                                                        type: 'number',
                                                        value: access.publicPort,
                                                        placeholder: defaultPort(database.type),
                                                        hint: '',
                                                        required: false,
                                                        readOnly: !canUpdate,
                                                    }}
                                                    error={errors.public_port}
                                                />
                                                <U06FieldInput
                                                    field={{
                                                        name: 'public_port_timeout',
                                                        label: 'Proxy timeout',
                                                        type: 'number',
                                                        value: access.publicPortTimeout,
                                                        placeholder: '3600',
                                                        hint: 'Timeout in seconds. The default is 3600.',
                                                        required: false,
                                                        readOnly: !canUpdate,
                                                    }}
                                                    error={errors.public_port_timeout}
                                                />
                                                <U06FieldInput
                                                    field={{
                                                        name: 'ports_mappings',
                                                        label: 'Port mappings',
                                                        type: 'text',
                                                        value: access.portsMappings,
                                                        placeholder: `3000:${defaultPort(database.type)}`,
                                                        hint: 'Comma-separated host-to-container mappings, for example 3000:5432.',
                                                        required: false,
                                                        readOnly: !canUpdate,
                                                    }}
                                                    error={errors.ports_mappings}
                                                />
                                            </div>
                                        </U06Card>
                                    ) : null}

                                    <U06Card
                                        title="Container"
                                        description="Docker options, configuration, and log forwarding for the database container."
                                    >
                                        <U06FieldInput
                                            field={{
                                                name: 'custom_docker_run_options',
                                                label: 'Custom Docker options',
                                                type: 'text',
                                                value: container.customDockerRunOptions,
                                                placeholder: '--cap-add SYS_ADMIN --device=/dev/fuse',
                                                hint: 'Add supported docker run options used when the container starts. Unsupported options can interfere with Coolify automation.',
                                                required: false,
                                                readOnly: !canUpdate,
                                            }}
                                            error={errors.custom_docker_run_options}
                                        />
                                        {configuration ? (
                                            <div className="border-t pt-4">
                                                <h3 className="text-[12px] font-semibold">Configuration</h3>
                                                <div className="mt-3">
                                                    <U06FieldInput
                                                        field={configuration}
                                                        error={errors[configuration.name]}
                                                    />
                                                </div>
                                            </div>
                                        ) : null}
                                        <div className="border-t pt-4">
                                            <U06Select
                                                name="is_log_drain_enabled"
                                                label="Log drain"
                                                value={container.isLogDrainEnabled ? '1' : ''}
                                                disabled={!canUpdate}
                                                hint="Forward container logs to the drain configured on the server."
                                                options={[
                                                    { value: '', label: 'Do not forward logs' },
                                                    { value: '1', label: 'Forward logs to the server drain' },
                                                ]}
                                            />
                                        </div>
                                    </U06Card>

                                    {hasInitScripts ? (
                                        <U06Card
                                            title="Initialization scripts"
                                            description="Run SQL files in order when PostgreSQL initializes for the first time."
                                        >
                                            <U06InitScripts scripts={initScripts} canUpdate={canUpdate} />
                                        </U06Card>
                                    ) : null}

                                    {canUpdate ? (
                                        <div className="flex items-center justify-end gap-2">
                                            <Button type="submit" disabled={processing}>
                                                {processing ? 'Saving…' : 'Save changes'}
                                            </Button>
                                        </div>
                                    ) : null}
                                </>
                            )}
                        </Form>
                    </div>
                </div>
            </div>
        </AppShell>
    );
}

function defaultPort(type: string): string {
    if (type === 'standalone-postgresql') {
        return '5432';
    }
    if (type === 'standalone-mysql' || type === 'standalone-mariadb') {
        return '3306';
    }
    if (type === 'standalone-mongodb') {
        return '27017';
    }
    if (type === 'standalone-clickhouse') {
        return '8123';
    }
    if (type === 'standalone-redis' || type === 'standalone-keydb' || type === 'standalone-dragonfly') {
        return '6379';
    }

    return '';
}

function statusDot(type: string): string {
    if (type === 'success') {
        return 'bg-emerald-500';
    }
    if (type === 'warning') {
        return 'bg-warning';
    }
    if (type === 'error') {
        return 'bg-destructive';
    }

    return 'bg-muted-foreground';
}
