import { Link } from '@inertiajs/react';
import { ArrowLeft, Database, HardDrive } from 'lucide-react';
import type { ReactNode } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import type { U10Environment, U10Project, U10Resource } from '@/components/shared/u10-types';
import { cn } from '@/lib/utils';

/**
 * The frame of a database storage screen: the same heading and settings
 * sidebar as the database Show page of U-06, so both stay one screen family.
 */
export default function U10DatabaseShell({
    shell,
    project,
    environment,
    database,
    active,
    children,
}: {
    shell: Shell;
    project: U10Project;
    environment: U10Environment;
    database: U10Resource;
    active: 'general' | 'storage';
    children: ReactNode;
}) {
    const base = `/project/${project.uuid}/environment/${environment.uuid}/database/${database.uuid}`;
    const environmentHref = `/project/${project.uuid}/environment/${environment.uuid}`;
    const sections = [
        { key: 'general', label: 'General', href: base, icon: Database },
        { key: 'storage', label: 'Persistent storage', href: `${base}/persistent-storage`, icon: HardDrive },
    ] as const;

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
                            <h1 className="truncate text-2xl leading-7 font-semibold tracking-tight">{database.name}</h1>
                            <span className="text-muted-foreground inline-flex items-center gap-1.5 text-[12px]">
                                <span aria-hidden="true" className={cn('size-1.5 rounded-full', statusDot(database.statusType))} />
                                {database.status}
                            </span>
                            <span className="text-muted-foreground text-[11px]">
                                {database.typeLabel}
                                {database.serverName ? ` on ${database.serverName}` : ''}
                            </span>
                        </div>
                    </div>
                </div>

                <div className="grid min-w-0 gap-6 xl:grid-cols-[190px_minmax(0,1fr)]">
                    <nav aria-label="Database settings" className="flex flex-col gap-0.5">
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

                    <div className="flex min-w-0 flex-col gap-5">{children}</div>
                </div>
            </div>
        </AppShell>
    );
}

function statusDot(type: string): string {
    switch (type) {
        case 'success':
            return 'bg-success';
        case 'warning':
            return 'bg-warning';
        case 'error':
            return 'bg-error';
        default:
            return 'bg-muted-foreground';
    }
}
