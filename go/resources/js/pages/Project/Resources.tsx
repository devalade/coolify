import { Link } from '@inertiajs/react';
import { Layers, Plus, Settings } from 'lucide-react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { buttonVariants } from '@/components/ui/button';
import { cn } from '@/lib/utils';

import { U03PageHeader } from './parts';
import type { U03EnvironmentDetail, U03ProjectDetail, U03Resource } from './types';

interface ResourcesProps {
    shell: Shell;
    project: U03ProjectDetail;
    environment: U03EnvironmentDetail;
    resources: U03Resource[];
    canCreate: boolean;
}

export default function Resources({ shell, project, environment, resources, canCreate }: ResourcesProps) {
    const environmentHref = `/project/${project.uuid}/environment/${environment.uuid}`;

    return (
        <AppShell
            shell={shell}
            title="Resources"
            breadcrumb={[
                { label: project.name, href: `/project/${project.uuid}` },
                { label: environment.name, href: environmentHref },
            ]}
        >
            <U03PageHeader
                title={environment.name}
                summary={
                    <>
                        {resources.length === 1 ? '1 resource' : `${resources.length} resources`} in{' '}
                        <Link href={`/project/${project.uuid}`} className="hover:underline">
                            {project.name}
                        </Link>
                    </>
                }
                actions={
                    <>
                        <a
                            href={`${environmentHref}/edit`}
                            aria-label={`Open settings for ${environment.name}`}
                            title="Environment settings"
                            className="text-muted-foreground hover:text-foreground flex size-8 items-center justify-center rounded-md transition-colors hover:bg-accent"
                        >
                            <Settings aria-hidden="true" className="size-4" />
                        </a>
                        {canCreate ? (
                            <a href={`${environmentHref}/new`} className={buttonVariants()}>
                                <Plus aria-hidden="true" className="size-3.5" />
                                New resource
                            </a>
                        ) : null}
                    </>
                }
            />

            {resources.length === 0 ? (
                <div className="bg-card flex min-h-40 flex-col items-center justify-center rounded-xl border border-dashed p-6 text-center">
                    <Layers aria-hidden="true" className="text-muted-foreground mb-3 size-6" />
                    <p className="text-[13px] font-medium">No resources yet</p>
                    <p className="text-muted-foreground mt-1 max-w-md text-[12px]">
                        Add an application, database, or service to this environment.
                    </p>
                    {canCreate ? (
                        <a
                            href={`${environmentHref}/new`}
                            className={buttonVariants({ variant: 'outline', className: 'mt-4' })}
                        >
                            <Plus aria-hidden="true" className="size-3.5" />
                            Add resource
                        </a>
                    ) : null}
                </div>
            ) : (
                <div className="bg-card overflow-hidden rounded-xl border shadow-sm">
                    <table className="w-full border-collapse text-left">
                        <thead>
                            <tr className="text-muted-foreground border-b text-[11px] font-medium">
                                <th scope="col" className="px-4 py-2.5 font-medium">
                                    Resource
                                </th>
                                <th scope="col" className="px-4 py-2.5 font-medium">
                                    Type
                                </th>
                                <th scope="col" className="px-4 py-2.5 font-medium">
                                    Status
                                </th>
                                <th scope="col" className="px-4 py-2.5 font-medium">
                                    Server
                                </th>
                                <th scope="col" className="px-4 py-2.5 font-medium">
                                    Domain
                                </th>
                            </tr>
                        </thead>
                        <tbody>
                            {resources.map((resource) => (
                                <tr
                                    key={`${resource.type}-${resource.uuid}`}
                                    className="relative border-b last:border-b-0 hover:bg-accent/40"
                                >
                                    <td className="px-4 py-3">
                                        <Link
                                            href={resource.href}
                                            aria-label={`Open ${resource.name}`}
                                            className="absolute inset-0"
                                        />
                                        <div className="relative flex min-w-0 items-center gap-3">
                                            <span className="bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-lg border">
                                                <Layers aria-hidden="true" className="size-4" />
                                            </span>
                                            <div className="min-w-0">
                                                <p className="truncate text-[13px] font-semibold">{resource.name}</p>
                                                {resource.description ? (
                                                    <p className="text-muted-foreground truncate text-[11px]">
                                                        {resource.description}
                                                    </p>
                                                ) : null}
                                            </div>
                                        </div>
                                    </td>
                                    <td className="text-muted-foreground px-4 py-3 text-[12px]">
                                        {resource.typeLabel}
                                    </td>
                                    <td className="px-4 py-3 text-[12px]">
                                        <span className="inline-flex items-center gap-1.5">
                                            <span
                                                aria-hidden="true"
                                                className={cn(
                                                    'size-1.5 shrink-0 rounded-full',
                                                    statusDot(resource.status),
                                                )}
                                            />
                                            <span className="truncate">{statusLabel(resource.status)}</span>
                                        </span>
                                    </td>
                                    <td className="text-muted-foreground px-4 py-3 text-[12px]">
                                        {resource.server || 'Unknown'}
                                    </td>
                                    <td className="text-muted-foreground px-4 py-3 text-[12px]">
                                        {resource.fqdn ? (
                                            <a
                                                href={resource.fqdn}
                                                target="_blank"
                                                rel="noopener noreferrer"
                                                className="relative z-10 hover:underline"
                                            >
                                                {displayDomain(resource.fqdn)}
                                            </a>
                                        ) : (
                                            '-'
                                        )}
                                    </td>
                                </tr>
                            ))}
                        </tbody>
                    </table>
                </div>
            )}
        </AppShell>
    );
}

function statusState(status: string): string {
    return String(status || 'unknown')
        .split(':')[0]
        .toLowerCase();
}

function statusLabel(status: string): string {
    const state = statusState(status);

    return state.charAt(0).toUpperCase() + state.slice(1);
}

function statusDot(status: string): string {
    const state = statusState(status);
    if (state === 'running') {
        return 'bg-emerald-500';
    }
    if (['starting', 'restarting', 'degraded'].includes(state)) {
        return 'bg-warning';
    }
    if (['exited', 'stopped', 'failed'].includes(state)) {
        return 'bg-destructive';
    }

    return 'bg-muted-foreground';
}

function displayDomain(fqdn: string): string {
    return fqdn
        .split(',')[0]
        .trim()
        .replace(/^https?:\/\//, '');
}
