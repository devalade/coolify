import { Link } from '@inertiajs/react';
import { ArrowLeft } from 'lucide-react';
import type { ReactNode } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { cn } from '@/lib/utils';

import type { U09Screen } from './types';

/** The frame of the shared screens: breadcrumb, heading, and section links. */
export default function SharedEnvShell({
    shell,
    screen,
    actions,
    children,
}: {
    shell: Shell;
    screen: U09Screen;
    actions?: ReactNode;
    children: ReactNode;
}) {
    const { project, environment, resource } = screen;
    const environmentHref = `/project/${project.uuid}/environment/${environment.uuid}`;
    const navLabel = screen.type === 'application' ? 'Application sections' : screen.type === 'service' ? 'Service sections' : 'Database settings';

    return (
        <AppShell
            shell={shell}
            title={resource.name}
            breadcrumb={[
                { label: project.name, href: `/project/${project.uuid}` },
                { label: environment.name, href: environmentHref },
                { label: resource.name, href: screen.baseHref },
            ]}
        >
            <div className="flex min-w-0 flex-col gap-6">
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
                            <h1 className="truncate text-[24px] leading-7 font-semibold tracking-tight">{resource.name}</h1>
                            {resource.status ? (
                                <span className="bg-card text-muted-foreground inline-flex shrink-0 items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px] font-medium">
                                    <span
                                        aria-hidden="true"
                                        className={cn(
                                            'size-1.5 shrink-0 rounded-full',
                                            resource.statusType === 'success' && 'bg-success',
                                            resource.statusType === 'warning' && 'bg-warning',
                                            resource.statusType === 'error' && 'bg-error',
                                        )}
                                    />
                                    {resource.status}
                                </span>
                            ) : null}
                            <span className="text-muted-foreground text-[11px]">{resource.kindLabel}</span>
                        </div>
                    </div>
                    {actions ? <div className="flex flex-wrap items-center gap-2">{actions}</div> : null}
                </div>

                <div className="grid min-w-0 gap-6 xl:grid-cols-[210px_minmax(0,1fr)]">
                    <nav aria-label={navLabel} className="flex flex-col gap-0.5">
                        {screen.links.map((link) => (
                            <Link
                                key={link.href}
                                href={link.href}
                                aria-current={link.active ? 'page' : undefined}
                                className={cn(
                                    'hover:bg-accent flex h-8 items-center gap-2.5 rounded-lg px-2 text-[13px] transition-colors',
                                    link.active && 'bg-accent font-medium',
                                )}
                            >
                                <span className="truncate">{link.label}</span>
                            </Link>
                        ))}
                    </nav>
                    <div className="flex min-w-0 flex-col gap-6">{children}</div>
                </div>
            </div>
        </AppShell>
    );
}

/** A settings card: a title row and an inset well, as DESIGN.md layers it. */
export function U09Card({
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
                    {description ? (
                        <p className="text-muted-foreground mt-0.5 text-[11px] leading-4">{description}</p>
                    ) : null}
                </div>
                {actions ? <div className="flex items-center gap-2">{actions}</div> : null}
            </div>
            <div className="bg-background flex flex-col gap-4 rounded-lg border p-4 shadow-sm">{children}</div>
        </section>
    );
}
