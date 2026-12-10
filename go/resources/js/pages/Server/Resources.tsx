import { Link, router } from '@inertiajs/react';
import { Play, RotateCw, Search, Square } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection, StatusBadge } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import ServerShell from '@/components/server/ServerShell';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

interface ResourceRow {
    uuid: string;
    name: string;
    href: string;
    project: string;
    environment: string;
    type: string;
    status: string;
    statusType: 'success' | 'warning' | 'error';
}

interface ContainerRow {
    id: string;
    names: string;
    image: string;
    state: string;
}

interface ResourcesProps {
    shell: Shell;
    server: ServerSummary;
    canManage: boolean;
    tab: 'managed' | 'unmanaged';
    search: string;
    sort: string;
    perPage: number;
    page: number;
    lastPage: number;
    total: number;
    from: number;
    to: number;
    resources: ResourceRow[];
    containers: ContainerRow[];
}

const stateType = (state: string): 'success' | 'warning' | 'error' => {
    if (state === 'running') {
        return 'success';
    }
    if (state === 'exited') {
        return 'error';
    }

    return 'warning';
};

export default function ServerResources({
    shell,
    server,
    canManage,
    tab,
    search,
    sort,
    perPage,
    page,
    lastPage,
    total,
    from,
    to,
    resources,
    containers,
}: ResourcesProps) {
    const [query, setQuery] = useState(search);
    const timer = useRef<ReturnType<typeof setTimeout> | null>(null);

    useEffect(() => {
        setQuery(search);
    }, [search]);

    const reload = (changes: Record<string, string | number>) => {
        router.get(
            `/server/${server.uuid}/resources`,
            { tab, search, sort, perPage, page, ...changes },
            { preserveState: true, preserveScroll: true, replace: true },
        );
    };

    const onSearch = (value: string) => {
        setQuery(value);
        if (timer.current) {
            clearTimeout(timer.current);
        }
        timer.current = setTimeout(() => reload({ search: value, page: 1 }), 300);
    };

    const sortButton = (column: string, label: string) => {
        const active = sort === `${column}_asc` || sort === `${column}_desc`;
        const direction = sort === `${column}_asc` ? 'asc' : 'desc';
        const next = active && direction === 'asc' ? `${column}_desc` : `${column}_asc`;

        return (
            <button
                type="button"
                className={`text-left text-[11px] font-medium ${active ? 'text-foreground' : 'text-muted-foreground'}`}
                onClick={() => reload({ sort: next, page: 1 })}
            >
                {label}
                {active ? (direction === 'asc' ? ' ↑' : ' ↓') : ''}
            </button>
        );
    };

    const containerAction = (container: ContainerRow, action: 'start' | 'stop' | 'restart') => {
        router.post(
            `/server/${server.uuid}/resources/unmanaged/${container.id}/${action}`,
            {},
            { preserveScroll: true },
        );
    };

    return (
        <ServerShell shell={shell} server={server} active="resources">
            <SettingsSection
                title="Resources"
                description="Review Coolify-managed resources and other Docker containers running on this server."
                actions={
                    <div className="flex items-center gap-2">
                        <div className="bg-muted inline-flex rounded-lg p-0.5">
                            <button
                                type="button"
                                className={`rounded-md px-3 py-1 text-[12px] ${tab === 'managed' ? 'bg-background shadow-sm' : 'text-muted-foreground'}`}
                                onClick={() => reload({ tab: 'managed', search: '', sort: 'name_asc', page: 1 })}
                            >
                                Managed
                            </button>
                            <button
                                type="button"
                                className={`rounded-md px-3 py-1 text-[12px] ${tab === 'unmanaged' ? 'bg-background shadow-sm' : 'text-muted-foreground'}`}
                                onClick={() => reload({ tab: 'unmanaged', search: '', sort: 'name_asc', page: 1 })}
                            >
                                Unmanaged
                            </button>
                        </div>
                        <Button size="sm" variant="outline" onClick={() => reload({})}>
                            <RotateCw aria-hidden="true" className="size-3.5" /> Refresh
                        </Button>
                    </div>
                }
            >
                <div className="relative mb-4 max-w-sm">
                    <Search
                        aria-hidden="true"
                        className="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2"
                    />
                    <Input
                        type="search"
                        value={query}
                        onChange={(event) => onSearch(event.target.value)}
                        placeholder="Search resources by name"
                        aria-label="Search resources by name"
                        className="h-8 pl-8 text-[12px]"
                    />
                </div>

                {tab === 'managed' ? (
                    resources.length === 0 ? (
                        <p className="text-muted-foreground py-6 text-center text-[12px]">
                            {search !== ''
                                ? 'No matching resources. Try another name or clear the search.'
                                : 'Resources assigned to this server will appear here.'}
                        </p>
                    ) : (
                        <div className="flex flex-col">
                            <div className="text-muted-foreground grid grid-cols-[minmax(0,2fr)_minmax(0,1fr)_minmax(0,1fr)_minmax(0,1fr)_minmax(0,1fr)] items-center gap-3 border-b px-1 pb-2">
                                {sortButton('name', 'Name')}
                                {sortButton('project', 'Project')}
                                {sortButton('environment', 'Environment')}
                                {sortButton('type', 'Type')}
                                {sortButton('status', 'Status')}
                            </div>
                            {resources.map((resource) => (
                                <div
                                    key={resource.uuid}
                                    className="grid grid-cols-[minmax(0,2fr)_minmax(0,1fr)_minmax(0,1fr)_minmax(0,1fr)_minmax(0,1fr)] items-center gap-3 border-b py-2.5 last:border-b-0"
                                >
                                    <Link
                                        href={resource.href}
                                        className="truncate text-[12px] font-medium hover:underline"
                                    >
                                        {resource.name}
                                    </Link>
                                    <span className="text-muted-foreground truncate text-[11px]">
                                        {resource.project}
                                    </span>
                                    <span className="text-muted-foreground truncate text-[11px]">
                                        {resource.environment}
                                    </span>
                                    <span className="text-muted-foreground text-[11px]">{resource.type}</span>
                                    <span>
                                        <StatusBadge status={resource.status} type={resource.statusType} />
                                    </span>
                                </div>
                            ))}
                        </div>
                    )
                ) : containers.length === 0 ? (
                    <p className="text-muted-foreground py-6 text-center text-[12px]">
                        {search !== ''
                            ? 'No matching containers. Try another name or clear the search.'
                            : 'All detected Docker containers are managed by Coolify.'}
                    </p>
                ) : (
                    <div className="flex flex-col">
                        <div className="text-muted-foreground grid grid-cols-[minmax(0,2fr)_minmax(0,2fr)_minmax(0,1fr)_auto] items-center gap-3 border-b px-1 pb-2">
                            {sortButton('name', 'Name')}
                            {sortButton('image', 'Image')}
                            {sortButton('status', 'Status')}
                            <span className="text-right text-[11px] font-medium">Actions</span>
                        </div>
                        {containers.map((container) => (
                            <div
                                key={container.id}
                                className="grid grid-cols-[minmax(0,2fr)_minmax(0,2fr)_minmax(0,1fr)_auto] items-center gap-3 border-b py-2.5 last:border-b-0"
                            >
                                <span className="truncate text-[12px] font-medium">{container.names}</span>
                                <span className="text-muted-foreground truncate font-mono text-[11px]">
                                    {container.image}
                                </span>
                                <span>
                                    <StatusBadge status={container.state} type={stateType(container.state)} />
                                </span>
                                <span className="flex justify-end gap-1">
                                    {canManage && ['running', 'exited', 'restarting'].includes(container.state) ? (
                                        <>
                                            {container.state === 'running' ? (
                                                <>
                                                    <Button
                                                        size="sm"
                                                        variant="ghost"
                                                        onClick={() => containerAction(container, 'restart')}
                                                    >
                                                        <RotateCw aria-hidden="true" className="size-3.5" /> Restart
                                                    </Button>
                                                    <Button
                                                        size="sm"
                                                        variant="ghost"
                                                        onClick={() => containerAction(container, 'stop')}
                                                    >
                                                        <Square aria-hidden="true" className="size-3.5" /> Stop
                                                    </Button>
                                                </>
                                            ) : container.state === 'exited' ? (
                                                <Button
                                                    size="sm"
                                                    variant="ghost"
                                                    onClick={() => containerAction(container, 'start')}
                                                    title="Start container"
                                                >
                                                    <Play aria-hidden="true" className="size-3.5" /> Start
                                                </Button>
                                            ) : (
                                                <Button
                                                    size="sm"
                                                    variant="ghost"
                                                    onClick={() => containerAction(container, 'stop')}
                                                    title="Stop container"
                                                >
                                                    <Square aria-hidden="true" className="size-3.5" /> Stop
                                                </Button>
                                            )}
                                        </>
                                    ) : null}
                                </span>
                            </div>
                        ))}
                    </div>
                )}

                {total > 0 ? (
                    <div className="text-muted-foreground mt-4 flex flex-wrap items-center justify-between gap-3 text-[12px]">
                        <span>
                            Showing {from}–{to} of {total}
                        </span>
                        <div className="flex items-center gap-2">
                            <Select
                                value={String(perPage)}
                                onValueChange={(value) => reload({ perPage: value ?? String(perPage), page: 1 })}
                            >
                                <SelectTrigger className="h-8 w-24">
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                    {[10, 25, 50, 100].map((size) => (
                                        <SelectItem key={size} value={String(size)}>
                                            {size} / page
                                        </SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                            <Button
                                size="sm"
                                variant="outline"
                                disabled={page <= 1}
                                onClick={() => reload({ page: page - 1 })}
                            >
                                Previous
                            </Button>
                            <span>
                                Page {page} of {lastPage}
                            </span>
                            <Button
                                size="sm"
                                variant="outline"
                                disabled={page >= lastPage}
                                onClick={() => reload({ page: page + 1 })}
                            >
                                Next
                            </Button>
                        </div>
                    </div>
                ) : null}
            </SettingsSection>
        </ServerShell>
    );
}
