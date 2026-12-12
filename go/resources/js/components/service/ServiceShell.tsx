import { Link } from '@inertiajs/react';
import {
    Activity,
    Archive,
    ArrowLeft,
    BarChart3,
    Clock,
    Compass,
    CopyPlus,
    FileCode2,
    FolderOpen,
    Globe,
    HardDrive,
    KeyRound,
    ScrollText,
    ShieldAlert,
    TerminalSquare,
    Tag,
    TriangleAlert,
    Webhook,
    Wrench,
} from 'lucide-react';
import type { ReactNode } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { cn } from '@/lib/utils';

import type { U08Environment, U08Project, U08Service } from './types';

export type U08Tab =
    | 'general'
    | 'domains'
    | 'compose'
    | 'storages'
    | 'backups'
    | 'maintenance'
    | 'logs'
    | 'terminal'
    | 'files'
    | 'analytics'
    | 'scheduled-tasks'
    | 'webhooks'
    | 'resource-operations'
    | 'tags'
    | 'vulnerabilities'
    | 'danger';

interface ServiceShellProps {
    shell: Shell;
    project: U08Project;
    environment: U08Environment;
    service: U08Service;
    active: U08Tab;
    actions?: ReactNode;
    children: ReactNode;
}

/**
 * The frame of a service screen: the name, its status, the container count of
 * the server, the link back to the environment, and the settings sidebar. It
 * is the part of App\Livewire\Project\Service\Heading and
 * x-service.configuration-sidebar that the U-08 screens need.
 */
export default function ServiceShell({
    shell,
    project,
    environment,
    service,
    active,
    actions,
    children,
}: ServiceShellProps) {
    const base = `/project/${project.uuid}/environment/${environment.uuid}/service/${service.uuid}`;
    const sections = [
        { key: 'general', label: 'General', href: base, icon: Compass },
        { key: 'domains', label: 'Domains', href: `${base}/domains`, icon: Globe },
        { key: 'compose', label: 'Docker Compose', href: `${base}/compose`, icon: FileCode2 },
        { key: 'storages', label: 'Persistent Storage', href: `${base}/storages`, icon: HardDrive },
        { key: 'backups', label: 'Backups', href: `${base}/backups`, icon: Archive },
        {
            key: 'environment-variables',
            label: 'Environment Variables',
            href: `${base}/environment-variables`,
            icon: KeyRound,
        },
        { key: 'scheduled-tasks', label: 'Scheduled Tasks', href: `${base}/scheduled-tasks`, icon: Clock },
        { key: 'webhooks', label: 'Webhooks', href: `${base}/webhooks`, icon: Webhook },
        {
            key: 'resource-operations',
            label: 'Resource Operations',
            href: `${base}/resource-operations`,
            icon: CopyPlus,
        },
        { key: 'maintenance', label: 'Maintenance', href: `${base}/maintenance`, icon: Wrench },
        { key: 'logs', label: 'Logs', href: `${base}/logs`, icon: ScrollText },
        { key: 'terminal', label: 'Terminal', href: `${base}/terminal`, icon: TerminalSquare },
        { key: 'files', label: 'Files', href: `${base}/files`, icon: FolderOpen },
        { key: 'analytics', label: 'Traffic', href: `${base}/analytics`, icon: BarChart3 },
        { key: 'vulnerabilities', label: 'Security', href: `${base}/vulnerabilities`, icon: ShieldAlert },
        { key: 'tags', label: 'Tags', href: `${base}/tags`, icon: Tag },
        { key: 'danger', label: 'Danger Zone', href: `${base}/danger`, icon: TriangleAlert },
    ] as const;

    return (
        <AppShell
            shell={shell}
            title={service.name}
            breadcrumb={[
                { label: project.name, href: `/project/${project.uuid}` },
                { label: environment.name, href: `/project/${project.uuid}/environment/${environment.uuid}` },
                { label: service.name, href: base },
            ]}
        >
            <div className="flex min-w-0 flex-col gap-6">
                <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0">
                        <Link
                            href={`/project/${project.uuid}/environment/${environment.uuid}`}
                            className="text-muted-foreground hover:text-foreground inline-flex items-center gap-1.5 text-[12px]"
                        >
                            <ArrowLeft aria-hidden="true" className="size-3.5" />
                            {environment.name}
                        </Link>
                        <div className="mt-1 flex min-w-0 flex-wrap items-center gap-2">
                            <h1 className="truncate text-[24px] leading-7 font-semibold tracking-tight">
                                {service.name}
                            </h1>
                            {service.statusLabel ? (
                                <ServiceStatusBadge status={service.statusLabel} type={service.statusType} />
                            ) : null}
                            {service.serviceType ? (
                                <span className="text-muted-foreground text-[11px]">One-click service</span>
                            ) : null}
                        </div>
                        <p className="text-muted-foreground mt-1 text-[12px]">
                            {service.description || `Compose stack on ${service.serverName || 'a server'}`}
                        </p>
                    </div>
                    {actions ? <div className="flex flex-wrap items-center gap-2">{actions}</div> : null}
                </div>

                <div className="grid min-w-0 gap-6 xl:grid-cols-[210px_minmax(0,1fr)]">
                    <nav aria-label="Service settings" className="flex flex-col gap-0.5">
                        {sections.map((section) => {
                            const Icon = section.icon;
                            const isActive = section.key === active;

                            return (
                                <Link
                                    key={section.key}
                                    href={section.href}
                                    aria-current={isActive ? 'page' : undefined}
                                    className={cn(
                                        'flex h-8 items-center gap-2.5 rounded-lg px-2 text-[13px] transition-colors hover:bg-accent',
                                        isActive && 'bg-accent font-medium',
                                    )}
                                >
                                    <Icon aria-hidden="true" className="size-3.5 shrink-0 opacity-80" />
                                    <span className="truncate">{section.label}</span>
                                </Link>
                            );
                        })}
                    </nav>
                    <div className="flex min-w-0 flex-col gap-6">{children}</div>
                </div>
            </div>
        </AppShell>
    );
}

/** The status dot and label of a service or one of its containers. */
export function ServiceStatusBadge({ status, type }: { status: string; type: 'success' | 'warning' | 'error' }) {
    return (
        <span className="bg-card text-muted-foreground inline-flex shrink-0 items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px] font-medium">
            <span
                aria-hidden="true"
                className={cn(
                    'size-1.5 shrink-0 rounded-full',
                    type === 'success' && 'bg-success',
                    type === 'warning' && 'bg-warning',
                    type === 'error' && 'bg-error',
                )}
            />
            {status}
        </span>
    );
}

/** A card with a title, a description, and its content, as application-settings-section. */
export function ServiceSection({
    title,
    description,
    actions,
    children,
    flush,
}: {
    title: string;
    description?: string;
    actions?: ReactNode;
    children: ReactNode;
    flush?: boolean;
}) {
    return (
        <section className="bg-card rounded-xl border shadow-sm">
            <header className="flex flex-wrap items-start justify-between gap-3 border-b px-4 py-3">
                <div className="min-w-0">
                    <h2 className="text-[13px] font-semibold">{title}</h2>
                    {description ? <p className="text-muted-foreground mt-0.5 text-[11px]">{description}</p> : null}
                </div>
                {actions ? <div className="flex flex-wrap items-center gap-2">{actions}</div> : null}
            </header>
            <div className={flush ? '' : 'px-4 py-4'}>{children}</div>
        </section>
    );
}

/** The metric tile of the backups page. */
export function ServiceMetric({ label, value }: { label: string; value: ReactNode }) {
    return (
        <div>
            <p className="text-muted-foreground text-[11px] font-medium">{label}</p>
            <p className="mt-1 text-xl font-semibold tabular-nums">{value}</p>
        </div>
    );
}

/** The inline activity dot used in the empty state of the screens. */
export function ServiceEmpty({ title, description }: { title: string; description: string }) {
    return (
        <div className="flex min-h-32 flex-col items-center justify-center px-4 py-8 text-center">
            <Activity aria-hidden="true" className="text-muted-foreground mb-3 size-5" />
            <p className="text-[13px] font-medium">{title}</p>
            <p className="text-muted-foreground mt-1 max-w-md text-[12px]">{description}</p>
        </div>
    );
}
