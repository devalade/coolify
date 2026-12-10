import { Link, usePage } from '@inertiajs/react';
import { ArrowLeft, Eye, GitBranch, RotateCcw, ScrollText, Server as ServerIcon, Settings2, SlidersHorizontal } from 'lucide-react';
import type { ReactNode } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { cn } from '@/lib/utils';

import type { ApplicationScreen } from './types';

export type U05Section = 'deployment' | 'previews' | 'rollback' | 'general' | 'advanced' | 'source';

/**
 * The frame of the U-05 screens: the name, its status, the server, and the
 * application sidebar. It follows App\Livewire\Project\Application\Heading and
 * x-application.configuration-sidebar; the sections that later UI tasks port
 * are added as those tasks land.
 */
export default function U05Shell({
    screen,
    active,
    actions,
    children,
}: {
    screen: ApplicationScreen;
    active: U05Section;
    actions?: ReactNode;
    children: ReactNode;
}) {
    const { shell } = usePage<{ shell: Shell }>().props;
    const { project, environment, application } = screen;
    const base = `/project/${project.uuid}/environment/${environment.uuid}/application/${application.uuid}`;
    const sections: { key: U05Section; label: string; href: string; icon: typeof Settings2 }[] = [
        { key: 'general', label: 'General', href: base, icon: Settings2 },
        { key: 'advanced', label: 'Advanced', href: `${base}/advanced`, icon: SlidersHorizontal },
    ];
    if (application.buildPack !== 'dockerimage') {
        sections.push({ key: 'source', label: 'Source', href: `${base}/source`, icon: GitBranch });
    }
    sections.push(
        { key: 'deployment', label: 'Deployment Logs', href: `${base}/deployment`, icon: ScrollText },
        { key: 'previews', label: 'Preview Deployments', href: `${base}/preview-deployments`, icon: Eye },
        { key: 'rollback', label: 'Rollback', href: `${base}/rollback`, icon: RotateCcw },
    );

    return (
        <AppShell
            shell={shell}
            title={application.name}
            breadcrumb={[
                { label: project.name, href: `/project/${project.uuid}` },
                { label: environment.name, href: `/project/${project.uuid}/environment/${environment.uuid}` },
                { label: application.name, href: base },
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
                            <h1 className="truncate text-[24px] leading-7 font-semibold tracking-tight">{application.name}</h1>
                            <StatusDot status={application.status} type={application.statusType} />
                            {application.server ? (
                                <span className="text-muted-foreground inline-flex items-center gap-1 text-[11px]">
                                    <ServerIcon aria-hidden="true" className="size-3" />
                                    {application.server}
                                </span>
                            ) : null}
                        </div>
                        {application.domains.length > 0 ? (
                            <p className="text-muted-foreground mt-1 truncate text-[12px]">{application.domains.join(', ')}</p>
                        ) : null}
                    </div>
                    {actions ? <div className="flex flex-wrap items-center gap-2">{actions}</div> : null}
                </div>

                <div className="grid min-w-0 gap-6 xl:grid-cols-[210px_minmax(0,1fr)]">
                    <nav aria-label="Application sections" className="flex flex-col gap-0.5">
                        {sections.map((section) => {
                            const Icon = section.icon;
                            const isActive = section.key === active;

                            return (
                                <Link
                                    key={section.key}
                                    href={section.href}
                                    aria-current={isActive ? 'page' : undefined}
                                    className={cn(
                                        'hover:bg-accent flex h-8 items-center gap-2.5 rounded-lg px-2 text-[13px] transition-colors',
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

/** The status dot and label of an application or a deployment. */
export function StatusDot({ status, type }: { status: string; type: string }) {
    return (
        <span className="bg-card text-muted-foreground inline-flex shrink-0 items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px] font-medium">
            <span
                aria-hidden="true"
                className={cn(
                    'size-1.5 shrink-0 rounded-full',
                    type === 'success' && 'bg-success',
                    type === 'warning' && 'bg-warning',
                    type === 'error' && 'bg-error',
                    type === 'neutral' && 'bg-muted-foreground',
                )}
            />
            {status}
        </span>
    );
}

/** The layer card of DESIGN.md: a title row and an inset well. */
export function U05Section({
    title,
    description,
    actions,
    children,
}: {
    title: string;
    description?: string;
    actions?: ReactNode;
    children: ReactNode;
}) {
    return (
        <section className="bg-card flex flex-col gap-2 rounded-xl border p-1.5 shadow-sm">
            <div className="flex flex-wrap items-start justify-between gap-3 px-2 py-1">
                <div className="min-w-0">
                    <h2 className="text-[13px] leading-5 font-semibold">{title}</h2>
                    {description ? <p className="text-muted-foreground mt-0.5 text-[11px] leading-4">{description}</p> : null}
                </div>
                {actions ? <div className="flex items-center gap-2">{actions}</div> : null}
            </div>
            <div className="bg-background rounded-lg border p-4 shadow-sm">{children}</div>
        </section>
    );
}

/** The same card without the inset padding, for a table. */
export function U05FlushSection({
    title,
    description,
    actions,
    children,
}: {
    title: string;
    description?: string;
    actions?: ReactNode;
    children: ReactNode;
}) {
    return (
        <section className="bg-card flex flex-col gap-2 rounded-xl border p-1.5 shadow-sm">
            <div className="flex flex-wrap items-start justify-between gap-3 px-2 py-1">
                <div className="min-w-0">
                    <h2 className="text-[13px] leading-5 font-semibold">{title}</h2>
                    {description ? <p className="text-muted-foreground mt-0.5 text-[11px] leading-4">{description}</p> : null}
                </div>
                {actions ? <div className="flex items-center gap-2">{actions}</div> : null}
            </div>
            <div className="bg-background overflow-hidden rounded-lg border shadow-sm">{children}</div>
        </section>
    );
}

export function U05Empty({ title, description }: { title: string; description: string }) {
    return (
        <div className="flex flex-col items-center gap-1 px-4 py-10 text-center">
            <p className="text-[13px] font-medium">{title}</p>
            <p className="text-muted-foreground max-w-sm text-[11px]">{description}</p>
        </div>
    );
}
