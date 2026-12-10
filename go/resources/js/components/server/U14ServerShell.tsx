import { Link } from '@inertiajs/react';
import { ArrowLeft, BarChart3, FileLock2, KeyRound, Network, Settings2, ShieldCheck } from 'lucide-react';
import type { ReactNode } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { cn } from '@/lib/utils';

import { StatusBadge } from './ServerShell';
import type { ServerSummary } from './types';

interface Section {
    key: string;
    label: string;
    href: string;
    icon: typeof Settings2;
    children?: { key: string; label: string; href: string }[];
}

interface U14ServerShellProps {
    shell: Shell;
    server: ServerSummary;
    active: 'proxy' | 'sentinel' | 'analytics';
    activeSub?: string;
    actions?: ReactNode;
    children: ReactNode;
}

/**
 * The frame of the proxy, Sentinel and analytics screens. It extends the
 * settings sidebar of ServerShell with the sections of this task.
 */
export default function U14ServerShell({ shell, server, active, activeSub, actions, children }: U14ServerShellProps) {
    const sections: Section[] = [
        { key: 'general', label: 'General', href: `/server/${server.uuid}`, icon: Settings2 },
        { key: 'private-key', label: 'Private Key', href: `/server/${server.uuid}/private-key`, icon: KeyRound },
        {
            key: 'ca-certificate',
            label: 'CA Certificate',
            href: `/server/${server.uuid}/ca-certificate`,
            icon: FileLock2,
        },
        {
            key: 'proxy',
            label: 'Proxy',
            href: `/server/${server.uuid}/proxy`,
            icon: Network,
            children: [
                { key: 'configuration', label: 'Configuration', href: `/server/${server.uuid}/proxy` },
                {
                    key: 'dynamic-confs',
                    label: 'Dynamic Configurations',
                    href: `/server/${server.uuid}/proxy/dynamic`,
                },
                {
                    key: 'certificates',
                    label: 'TLS Certificates',
                    href: `/server/${server.uuid}/proxy/certificates`,
                },
                { key: 'logs', label: 'Logs', href: `/server/${server.uuid}/proxy/logs` },
            ],
        },
        {
            key: 'sentinel',
            label: 'Sentinel',
            href: `/server/${server.uuid}/sentinel`,
            icon: ShieldCheck,
            children: [
                { key: 'configuration', label: 'Configuration', href: `/server/${server.uuid}/sentinel` },
                { key: 'logs', label: 'Logs', href: `/server/${server.uuid}/sentinel/logs` },
            ],
        },
        { key: 'analytics', label: 'Analytics', href: `/server/${server.uuid}/analytics`, icon: BarChart3 },
    ];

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
                            <h1 className="truncate text-[24px] leading-7 font-semibold tracking-tight">
                                {server.name}
                            </h1>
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
                                <div key={section.key} className="flex flex-col gap-0.5">
                                    <Link
                                        href={section.href}
                                        aria-current={isActive && !section.children ? 'page' : undefined}
                                        className={cn(
                                            'flex h-8 items-center gap-2.5 rounded-lg px-2 text-[13px] transition-colors hover:bg-accent',
                                            isActive && 'bg-accent font-medium',
                                        )}
                                    >
                                        <Icon aria-hidden="true" className="size-3.5 shrink-0 opacity-80" />
                                        <span className="truncate">{section.label}</span>
                                    </Link>
                                    {isActive && section.children ? (
                                        <div className="border-border ml-5 flex flex-col gap-0.5 border-l pl-2">
                                            {section.children.map((child) => (
                                                <Link
                                                    key={child.key}
                                                    href={child.href}
                                                    aria-current={child.key === activeSub ? 'page' : undefined}
                                                    className={cn(
                                                        'flex h-7 items-center rounded-md px-2 text-[12px] transition-colors hover:bg-accent',
                                                        child.key === activeSub && 'bg-accent font-medium',
                                                    )}
                                                >
                                                    {child.label}
                                                </Link>
                                            ))}
                                        </div>
                                    ) : null}
                                </div>
                            );
                        })}
                    </nav>
                    <div className="flex min-w-0 flex-col gap-6">{children}</div>
                </div>
            </div>
        </AppShell>
    );
}
