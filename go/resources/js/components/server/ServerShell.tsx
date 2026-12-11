import { Link } from '@inertiajs/react';
import {
    Activity,
    ArrowLeft,
    ArrowRightLeft,
    BarChart3,
    Boxes,
    Cloud,
    Container,
    FileLock2,
    Gauge,
    Github,
    KeyRound,
    ListChecks,
    Network,
    Send,
    Settings2,
    Shield,
    ShieldAlert,
    ShieldCheck,
    SlidersHorizontal,
    SquareTerminal,
    Trash2,
    TriangleAlert,
} from 'lucide-react';
import type { ReactNode } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { cn } from '@/lib/utils';

import type { ServerSummary } from './types';

export type ServerSection =
    | 'general'
    | 'advanced'
    | 'swarm'
    | 'private-key'
    | 'ca-certificate'
    | 'cloud-provider-token'
    | 'validate'
    | 'proxy'
    | 'sentinel'
    | 'analytics'
    | 'cloudflare-tunnel'
    | 'resources'
    | 'terminal'
    | 'security'
    | 'patches'
    | 'vulnerabilities'
    | 'destinations'
    | 'registries'
    | 'docker-cleanup'
    | 'images'
    | 'github-runners'
    | 'log-drains'
    | 'metrics'
    | 'transfer'
    | 'danger';

interface ServerNavItem {
    key: ServerSection;
    label: string;
    href: string;
    icon: typeof Settings2;
    children?: { key: string; label: string; href: string }[];
}

interface ServerShellProps {
    shell: Shell;
    server: ServerSummary;
    active: ServerSection;
    /** The selected child of a section with children (proxy, sentinel). */
    activeSub?: string;
    actions?: ReactNode;
    children: ReactNode;
}

function serverNav(uuid: string, canOpenTerminal: boolean): { label: string; items: ServerNavItem[] }[] {
    const base = `/server/${uuid}`;

    return [
        {
            label: 'Settings',
            items: [
                { key: 'general', label: 'General', href: base, icon: Settings2 },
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
                { key: 'validate', label: 'Validation', href: `${base}/validate`, icon: ListChecks },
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
            label: 'Networking',
            items: [
                {
                    key: 'cloudflare-tunnel',
                    label: 'Cloudflare Tunnel',
                    href: `${base}/cloudflare-tunnel`,
                    icon: Cloud,
                },
            ],
        },
        {
            label: 'Platform',
            items: [
                {
                    key: 'proxy',
                    label: 'Proxy',
                    href: `${base}/proxy`,
                    icon: Network,
                    children: [
                        { key: 'configuration', label: 'Configuration', href: `${base}/proxy` },
                        { key: 'dynamic-confs', label: 'Dynamic Configurations', href: `${base}/proxy/dynamic` },
                        { key: 'certificates', label: 'TLS Certificates', href: `${base}/proxy/certificates` },
                        { key: 'logs', label: 'Logs', href: `${base}/proxy/logs` },
                    ],
                },
                {
                    key: 'sentinel',
                    label: 'Sentinel',
                    href: `${base}/sentinel`,
                    icon: ShieldCheck,
                    children: [
                        { key: 'configuration', label: 'Configuration', href: `${base}/sentinel` },
                        { key: 'logs', label: 'Logs', href: `${base}/sentinel/logs` },
                    ],
                },
                { key: 'analytics', label: 'Analytics', href: `${base}/analytics`, icon: BarChart3 },
                { key: 'resources', label: 'Resources', href: `${base}/resources`, icon: Boxes },
                ...(canOpenTerminal
                    ? [{ key: 'terminal' as const, label: 'Terminal', href: `${base}/terminal`, icon: SquareTerminal }]
                    : []),
            ],
        },
        {
            label: 'Operations',
            items: [
                { key: 'destinations', label: 'Destinations', href: `${base}/destinations`, icon: Network },
                { key: 'registries', label: 'Registries', href: `${base}/registries`, icon: Container },
                { key: 'docker-cleanup', label: 'Docker Cleanup', href: `${base}/docker-cleanup`, icon: Activity },
                { key: 'images', label: 'Docker Images', href: `${base}/images`, icon: Container },
                { key: 'github-runners', label: 'GitHub Runners', href: `${base}/github-runners`, icon: Github },
                { key: 'log-drains', label: 'Log Drains', href: `${base}/log-drains`, icon: Send },
                { key: 'metrics', label: 'Metrics', href: `${base}/metrics`, icon: Gauge },
                { key: 'transfer', label: 'Transfer', href: `${base}/transfer`, icon: ArrowRightLeft },
            ],
        },
        {
            label: 'Danger',
            items: [{ key: 'danger', label: 'Delete Server', href: `${base}/danger`, icon: Trash2 }],
        },
    ];
}

/**
 * The frame of every server screen: the name, its status, the link back to the
 * list, and the one settings sidebar (App\Livewire\Server\Navbar and
 * x-server.sidebar). New server screens add their entry here.
 */
export default function ServerShell({ shell, server, active, activeSub, actions, children }: ServerShellProps) {
    // navbar.blade.php: the user can access the terminal and the server is functional.
    const groups = serverNav(server.uuid, shell.terminalAccess && server.isFunctional);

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
                                        <div key={item.key} className="flex flex-col gap-0.5">
                                            <Link
                                                href={item.href}
                                                aria-current={isActive && !item.children ? 'page' : undefined}
                                                className={cn(
                                                    'flex h-8 items-center gap-2.5 rounded-lg px-2 text-[13px] transition-colors hover:bg-accent',
                                                    isActive && 'bg-accent font-medium',
                                                )}
                                            >
                                                <Icon aria-hidden="true" className="size-3.5 shrink-0 opacity-80" />
                                                <span className="truncate">{item.label}</span>
                                            </Link>
                                            {isActive && item.children ? (
                                                <div className="border-border ml-5 flex flex-col gap-0.5 border-l pl-2">
                                                    {item.children.map((child) => (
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
                            </div>
                        ))}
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
