import { Link } from '@inertiajs/react';
import {
    Activity,
    ArrowLeft,
    Cloud,
    Container,
    FileLock2,
    KeyRound,
    Network,
    Settings2,
    Shield,
    ShieldAlert,
    SlidersHorizontal,
    Trash2,
    TriangleAlert,
} from 'lucide-react';
import type { ReactNode } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { cn } from '@/lib/utils';

import type { ServerSummary } from './types';
import { StatusBadge } from './ServerShell';

export type U15Section =
    | 'advanced'
    | 'ca-certificate'
    | 'cloud-provider-token'
    | 'danger'
    | 'destinations'
    | 'docker-cleanup'
    | 'images'
    | 'patches'
    | 'private-key'
    | 'registries'
    | 'security'
    | 'swarm'
    | 'vulnerabilities';

interface U15ServerShellProps {
    shell: Shell;
    server: ServerSummary;
    active: U15Section;
    actions?: ReactNode;
    children: ReactNode;
}

/**
 * The frame of a U-15 server screen: the name, its status, the link back to the
 * list, and the settings sidebar. It mirrors x-server.sidebar without touching
 * the U-13 shell that the private key and CA certificate screens use.
 */
export default function U15ServerShell({ shell, server, active, actions, children }: U15ServerShellProps) {
    const base = `/server/${server.uuid}`;
    const groups: {
        label: string;
        items: { key: U15Section; label: string; href: string; icon: typeof Settings2 }[];
    }[] = [
        {
            label: 'Settings',
            items: [
                { key: 'advanced', label: 'Advanced', href: `${base}/advanced`, icon: SlidersHorizontal },
                { key: 'swarm', label: 'Swarm', href: `${base}/swarm`, icon: Network },
                { key: 'private-key', label: 'Private Key', href: `${base}/private-key`, icon: KeyRound },
                { key: 'ca-certificate', label: 'CA Certificate', href: `${base}/ca-certificate`, icon: FileLock2 },
                {
                    key: 'cloud-provider-token',
                    label: 'Cloud Provider Token',
                    href: `${base}/cloud-provider-token`,
                    icon: Cloud,
                },
            ],
        },
        {
            label: 'Security',
            items: [
                { key: 'security', label: 'Overview', href: `${base}/security`, icon: Shield },
                { key: 'patches', label: 'Patching', href: `${base}/security/patches`, icon: ShieldAlert },
                {
                    key: 'vulnerabilities',
                    label: 'Vulnerabilities',
                    href: `${base}/security/vulnerabilities`,
                    icon: TriangleAlert,
                },
            ],
        },
        {
            label: 'Docker',
            items: [
                { key: 'destinations', label: 'Destinations', href: `${base}/destinations`, icon: Network },
                { key: 'registries', label: 'Registries', href: `${base}/registries`, icon: Container },
                { key: 'docker-cleanup', label: 'Docker Cleanup', href: `${base}/docker-cleanup`, icon: Activity },
                { key: 'images', label: 'Docker Images', href: `${base}/images`, icon: Container },
            ],
        },
        {
            label: 'Danger',
            items: [{ key: 'danger', label: 'Delete Server', href: `${base}/danger`, icon: Trash2 }],
        },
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
                    <nav aria-label="Server configuration sections" className="flex flex-col gap-3">
                        {groups.map((group) => (
                            <div key={group.label} className="flex flex-col gap-0.5">
                                <p className="text-muted-foreground px-2 text-[10px] font-semibold tracking-wide uppercase">
                                    {group.label}
                                </p>
                                {group.items.map((item) => {
                                    const Icon = item.icon;
                                    const isActive = item.key === active;

                                    return (
                                        <Link
                                            key={item.key}
                                            href={item.href}
                                            aria-current={isActive ? 'page' : undefined}
                                            className={cn(
                                                'flex h-8 items-center gap-2.5 rounded-lg px-2 text-[13px] transition-colors hover:bg-accent',
                                                isActive && 'bg-accent font-medium',
                                            )}
                                        >
                                            <Icon aria-hidden="true" className="size-3.5 shrink-0 opacity-80" />
                                            <span className="truncate">{item.label}</span>
                                        </Link>
                                    );
                                })}
                            </div>
                        ))}
                    </nav>
                    <div className="flex min-w-0 flex-col gap-6">{children}</div>
                </div>
            </div>
        </AppShell>
    );
}
