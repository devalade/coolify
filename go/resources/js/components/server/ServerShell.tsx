import { Link } from '@inertiajs/react';
import { ArrowLeft, FileLock2, KeyRound, Settings2 } from 'lucide-react';
import type { ReactNode } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { cn } from '@/lib/utils';

import type { ServerSummary } from './types';

interface ServerShellProps {
    shell: Shell;
    server: ServerSummary;
    active: 'general' | 'private-key' | 'ca-certificate';
    actions?: ReactNode;
    children: ReactNode;
}

/**
 * The frame of a server screen: the name, its status, the link back to the
 * list, and the settings sidebar. It is the part of App\Livewire\Server\Navbar
 * and x-server.sidebar that the U-13 screens need.
 */
export default function ServerShell({ shell, server, active, actions, children }: ServerShellProps) {
    const sections = [
        { key: 'general', label: 'General', href: `/server/${server.uuid}`, icon: Settings2 },
        { key: 'private-key', label: 'Private Key', href: `/server/${server.uuid}/private-key`, icon: KeyRound },
        {
            key: 'ca-certificate',
            label: 'CA Certificate',
            href: `/server/${server.uuid}/ca-certificate`,
            icon: FileLock2,
        },
    ] as const;

    return (
        <AppShell shell={shell} title={server.name}>
            <div className="flex min-w-0 flex-col gap-6">
                <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0">
                        <Link
                            href="/servers"
                            className="text-muted-foreground hover:text-foreground inline-flex items-center gap-1.5 text-[12px]"
                        >
                            <ArrowLeft aria-hidden="true" className="size-3.5" />
                            Servers
                        </Link>
                        <div className="mt-1 flex min-w-0 flex-wrap items-center gap-2">
                            <h1 className="truncate text-[24px] leading-7 font-semibold tracking-tight">{server.name}</h1>
                            <StatusBadge status={server.status} type={server.statusType} />
                            {server.isTransferred ? (
                                <span className="text-muted-foreground text-[11px]">
                                    Managed by another Coolify instance
                                </span>
                            ) : null}
                        </div>
                        {server.description ? (
                            <p className="text-muted-foreground mt-1 text-[12px]">{server.description}</p>
                        ) : null}
                    </div>
                    {actions ? <div className="flex flex-wrap items-center gap-2">{actions}</div> : null}
                </div>

                <div className="grid min-w-0 gap-6 xl:grid-cols-[210px_minmax(0,1fr)]">
                    <nav aria-label="Server configuration sections" className="flex flex-col gap-0.5">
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

export function StatusBadge({ status, type }: { status: string; type: 'success' | 'warning' | 'error' }) {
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
export function SettingsSection({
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
        <section className="bg-card rounded-xl border shadow-sm">
            <header className="flex flex-wrap items-start justify-between gap-3 border-b px-4 py-3">
                <div className="min-w-0">
                    <h2 className="text-[13px] font-semibold">{title}</h2>
                    {description ? <p className="text-muted-foreground mt-0.5 text-[11px]">{description}</p> : null}
                </div>
                {actions ? <div className="flex flex-wrap items-center gap-2">{actions}</div> : null}
            </header>
            <div className="px-4 py-4">{children}</div>
        </section>
    );
}
