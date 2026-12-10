import { Link } from '@inertiajs/react';
import { ArrowLeft, Boxes, Server as ServerIcon } from 'lucide-react';
import { useEffect, useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { cn } from '@/lib/utils';

interface CanvasNode {
    id: string;
    name: string;
    type: string;
    zone: string;
    status?: string;
    context?: string;
    link?: string | null;
    deployment?: { status?: string; label?: string; url?: string | null } | null;
}

interface CanvasZone {
    id: string;
    name: string;
}

interface CanvasPayload {
    nodes: CanvasNode[];
    zones?: CanvasZone[];
}

interface DashboardCanvasProps {
    shell: Shell;
    teamId: number;
}

/** The dashboard canvas of App\Livewire\Dashboard\Canvas, rendered from the canvas API. */
export default function DashboardCanvas({ shell, teamId }: DashboardCanvasProps) {
    const [payload, setPayload] = useState<CanvasPayload | null>(null);
    const [error, setError] = useState(false);

    useEffect(() => {
        let cancelled = false;
        void fetch('/canvas/api/dashboard/canvas', {
            headers: { Accept: 'application/json', 'X-Canvas-Team': String(teamId) },
        })
            .then(async (response) => {
                if (!response.ok) {
                    throw new Error(`canvas: ${response.status}`);
                }
                return (await response.json()) as CanvasPayload;
            })
            .then((data) => {
                if (!cancelled) {
                    setPayload(data);
                }
            })
            .catch(() => {
                if (!cancelled) {
                    setError(true);
                }
            });

        return () => {
            cancelled = true;
        };
    }, [teamId]);

    const servers = payload?.zones ?? [];
    const nodes = payload?.nodes ?? [];
    const byZone = new Map<string, CanvasNode[]>();
    for (const node of nodes) {
        const zone = node.zone ?? '';
        byZone.set(zone, [...(byZone.get(zone) ?? []), node]);
    }

    return (
        <AppShell shell={shell} title="Dashboard canvas">
            <div className="flex min-w-0 flex-col gap-4">
                <div className="flex items-center justify-between gap-3">
                    <div>
                        <h1 className="text-[20px] font-semibold tracking-tight">Dashboard canvas</h1>
                        <p className="text-muted-foreground text-[12px]">
                            Every server of the team with the resources it runs.
                        </p>
                    </div>
                    <Link
                        href="/"
                        className="bg-card flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-[12px]"
                    >
                        <ArrowLeft aria-hidden="true" className="size-3.5" />
                        List view
                    </Link>
                </div>

                {error ? (
                    <p className="bg-card rounded-xl border border-dashed p-6 text-center text-[12px]">
                        The canvas could not be loaded. The canvas API is available to team admins and owners.
                    </p>
                ) : payload === null ? (
                    <p className="text-muted-foreground text-[12px]">Loading the canvas...</p>
                ) : servers.length === 0 ? (
                    <p className="bg-card rounded-xl border border-dashed p-6 text-center text-[12px]">
                        No servers yet.
                    </p>
                ) : (
                    <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
                        {servers.map((server) => {
                            const resources = byZone.get(server.id) ?? [];
                            return (
                                <section
                                    key={server.id}
                                    aria-label={server.name}
                                    className="bg-card rounded-xl border shadow-sm"
                                >
                                    <header className="flex items-center gap-2 border-b px-3 py-2">
                                        <span className="bg-muted flex size-7 items-center justify-center rounded-lg border">
                                            <ServerIcon aria-hidden="true" className="size-3.5" />
                                        </span>
                                        <a
                                            href={`/server/${server.id}`}
                                            className="min-w-0 flex-1 truncate text-[13px] font-semibold hover:underline"
                                        >
                                            {server.name}
                                        </a>
                                        <span className="text-muted-foreground text-[11px]">{resources.length}</span>
                                    </header>
                                    <div className="flex flex-col gap-1 p-2">
                                        {resources.length === 0 ? (
                                            <p className="text-muted-foreground px-2 py-3 text-[11px]">
                                                No resources on this server.
                                            </p>
                                        ) : (
                                            resources.map((node) => (
                                                <a
                                                    key={node.id}
                                                    href={node.link ?? '#'}
                                                    className="hover:bg-muted/50 flex min-w-0 items-center gap-2 rounded-lg px-2 py-1.5"
                                                >
                                                    <span
                                                        aria-hidden="true"
                                                        className={cn(
                                                            'size-2 shrink-0 rounded-full',
                                                            node.status === 'running'
                                                                ? 'bg-emerald-500'
                                                                : node.status === 'starting' ||
                                                                    node.status === 'restarting'
                                                                  ? 'bg-amber-500'
                                                                  : 'bg-neutral-400',
                                                        )}
                                                    />
                                                    <span className="min-w-0 flex-1">
                                                        <span className="block truncate text-[12px] font-medium">
                                                            {node.name}
                                                        </span>
                                                        {node.context ? (
                                                            <span className="text-muted-foreground block truncate text-[10px]">
                                                                {node.context}
                                                            </span>
                                                        ) : null}
                                                    </span>
                                                    {node.deployment?.status ? (
                                                        <span className="shrink-0 rounded-full bg-amber-100 px-1.5 py-0.5 text-[9px] font-medium text-amber-700">
                                                            {node.deployment.status}
                                                        </span>
                                                    ) : null}
                                                </a>
                                            ))
                                        )}
                                    </div>
                                </section>
                            );
                        })}
                    </div>
                )}

                {payload !== null && nodes.length === 0 && servers.length > 0 ? (
                    <p className="text-muted-foreground flex items-center gap-2 text-[11px]">
                        <Boxes aria-hidden="true" className="size-3.5" />
                        The team has no resources yet.
                    </p>
                ) : null}
            </div>
        </AppShell>
    );
}
