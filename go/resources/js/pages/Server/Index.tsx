import { Link } from '@inertiajs/react';
import { Plus, Search, Server as ServerIcon } from 'lucide-react';
import { useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { buttonVariants } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { cn } from '@/lib/utils';

import type { ServerRow } from '@/components/server/types';

interface IndexProps {
    shell: Shell;
    servers: ServerRow[];
    canCreate: boolean;
}

export default function ServerIndex({ shell, servers, canCreate }: IndexProps) {
    const [search, setSearch] = useState('');

    const query = search.trim().toLowerCase();
    const filtered = query
        ? servers.filter((server) =>
              [server.name, server.description, server.status].some((value) => value.toLowerCase().includes(query)),
          )
        : servers;

    return (
        <AppShell shell={shell} title="Servers">
            <div className="flex flex-col gap-5">
                <div className="flex flex-wrap items-center justify-between gap-3">
                    <h1 className="text-[24px] leading-7 font-semibold tracking-tight">Servers</h1>
                    {canCreate ? (
                        <Link href="/servers/new" className={buttonVariants()}>
                            <Plus aria-hidden="true" className="size-3.5" />
                            New server
                        </Link>
                    ) : null}
                </div>

                {servers.length === 0 ? (
                    <div className="bg-card flex min-h-36 flex-col items-center justify-center rounded-xl border border-dashed p-6 text-center">
                        <ServerIcon aria-hidden="true" className="text-muted-foreground/60 size-6" />
                        <h2 className="mt-3 text-[13px] font-semibold">No servers yet</h2>
                        <p className="text-muted-foreground mt-1 text-[12px]">
                            Add a server to deploy applications, databases, and services.
                        </p>
                    </div>
                ) : (
                    <>
                        <div className="relative w-full sm:max-w-sm">
                            <Search
                                aria-hidden="true"
                                className="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2"
                            />
                            <Input
                                type="search"
                                aria-label="Search servers"
                                placeholder="Search servers"
                                value={search}
                                onChange={(event) => setSearch(event.target.value)}
                                className="pl-8"
                            />
                        </div>

                        <div className="bg-card overflow-x-auto rounded-xl border shadow-sm">
                            <div className="text-muted-foreground grid grid-cols-[minmax(0,1fr)_auto] gap-3 sm:grid-cols-[minmax(0,1fr)_5rem_9.5rem] border-b px-4 py-2.5 text-[11px] font-medium">
                                <div>Server</div>
                                <div className="hidden sm:block">Resources</div>
                                <div>Status</div>
                            </div>
                            {filtered.map((server) => (
                                <Link
                                    key={server.uuid}
                                    href={server.href}
                                    className="hover:bg-accent/40 grid min-h-14 grid-cols-[minmax(0,1fr)_auto] gap-3 sm:grid-cols-[minmax(0,1fr)_5rem_9.5rem] items-center border-b px-4 py-2.5 text-[12px] transition-colors last:border-b-0"
                                >
                                    <div className="flex min-w-0 items-center gap-3">
                                        <span className="bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-lg border">
                                            <ServerIcon aria-hidden="true" className="size-4" />
                                        </span>
                                        <div className="min-w-0">
                                            <p className="truncate text-[13px] font-semibold">{server.name}</p>
                                            {server.description ? (
                                                <p className="text-muted-foreground truncate text-[11px]">
                                                    {server.description}
                                                </p>
                                            ) : null}
                                        </div>
                                    </div>
                                    <div className="text-muted-foreground hidden text-[12px] font-medium sm:block">
                                        {server.resourceCount}
                                    </div>
                                    <div className="flex items-center gap-1.5 text-[13px]">
                                        <span
                                            aria-hidden="true"
                                            className={cn(
                                                'size-1.5 shrink-0 rounded-full',
                                                server.statusType === 'success' && 'bg-success',
                                                server.statusType === 'warning' && 'bg-warning',
                                                server.statusType === 'error' && 'bg-error',
                                            )}
                                        />
                                        <span>{server.status}</span>
                                    </div>
                                </Link>
                            ))}
                            {filtered.length === 0 ? (
                                <div className="flex min-h-40 flex-col items-center justify-center px-6 text-center">
                                    <Search aria-hidden="true" className="text-muted-foreground/60 mb-3 size-5" />
                                    <p className="text-[13px] font-medium">No matching servers</p>
                                    <p className="text-muted-foreground mt-1 text-[12px]">Try a different search.</p>
                                </div>
                            ) : null}
                        </div>
                    </>
                )}
            </div>
        </AppShell>
    );
}
