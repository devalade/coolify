import { router } from '@inertiajs/react';
import { Search } from 'lucide-react';
import { Fragment, useEffect, useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import TablePager from '@/components/team/TablePager';
import TeamTabs, { type Pagination, type TeamNav } from '@/components/team/TeamTabs';
import { Input } from '@/components/ui/input';

interface AuditEvent {
    id: number;
    actorName: string;
    actorEmail: string | null;
    actorToken: string | null;
    activity: string;
    event: string;
    source: string;
    action: string;
    actionName: string;
    createdAt: string;
    changes: { field: string; old: string; new: string }[];
}

interface Filters {
    search: string;
    action: string;
    source: string;
    sort: string;
}

interface Props {
    shell: Shell;
    nav: TeamNav;
    events: AuditEvent[];
    pagination: Pagination;
    actionOptions: { value: string; label: string }[];
    filters: Filters;
}

const SOURCES = [
    { value: 'all', label: 'All sources' },
    { value: 'ui', label: 'Web UI' },
    { value: 'api', label: 'API' },
    { value: 'mcp', label: 'MCP' },
    { value: 'webhook', label: 'Webhook' },
];

const COLUMNS = [
    { key: 'actor', label: 'Actor' },
    { key: 'activity', label: 'Activity' },
    { key: 'source', label: 'Source' },
    { key: 'time', label: 'Time' },
];

export default function AuditLog({ shell, nav, events, pagination, actionOptions, filters }: Props) {
    const [search, setSearch] = useState(filters.search);
    const [expanded, setExpanded] = useState<number | null>(null);

    const visit = (change: Partial<Filters> & { page?: number; perPage?: number }) => {
        const next = { ...filters, perPage: pagination.perPage, ...change };
        router.get(
            '/team/audit-log',
            {
                search: next.search || undefined,
                action: next.action === 'all' ? undefined : next.action,
                source: next.source === 'all' ? undefined : next.source,
                sort: next.sort === 'time-desc' ? undefined : next.sort,
                perPage: next.perPage === 25 ? undefined : next.perPage,
                page: change.page && change.page > 1 ? change.page : undefined,
            },
            { preserveState: true, preserveScroll: true, replace: true },
        );
    };

    useEffect(() => {
        if (search === filters.search) {
            return;
        }
        const timer = window.setTimeout(() => visit({ search }), 300);

        return () => window.clearTimeout(timer);
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [search]);

    const sortBy = (key: string) => {
        const [column, direction] = filters.sort.split('-');
        visit({
            sort: `${key}-${column === key && direction === 'asc' ? 'desc' : column === key ? 'asc' : key === 'time' ? 'desc' : 'asc'}`,
        });
    };

    return (
        <AppShell shell={shell} title="Audit log">
            <div className="flex flex-col gap-5">
                <TeamTabs active="audit-log" nav={nav} />

                <section className="bg-card rounded-xl border">
                    <header className="border-b px-4 py-3">
                        <h2 className="text-[13px] font-semibold">Audit log</h2>
                        <p className="text-muted-foreground text-[11px]">
                            Activity from the last 90 days for the current team.
                        </p>
                    </header>

                    <div className="flex flex-col gap-2 border-b p-3 sm:flex-row sm:items-center">
                        <div className="relative min-w-0 flex-1 sm:max-w-sm">
                            <Search
                                aria-hidden="true"
                                className="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2"
                            />
                            <Input
                                type="search"
                                aria-label="Search activity"
                                placeholder="Search activity"
                                className="h-8 pl-8 text-[12px]"
                                value={search}
                                onChange={(event) => setSearch(event.target.value)}
                            />
                        </div>
                        <select
                            aria-label="Filter by action"
                            value={filters.action}
                            onChange={(event) => visit({ action: event.target.value })}
                            className="border-input h-8 rounded-md border bg-transparent px-2 text-[12px]"
                        >
                            {actionOptions.map((option) => (
                                <option key={option.value} value={option.value}>
                                    {option.label}
                                </option>
                            ))}
                        </select>
                        <select
                            aria-label="Filter by source"
                            value={filters.source}
                            onChange={(event) => visit({ source: event.target.value })}
                            className="border-input h-8 rounded-md border bg-transparent px-2 text-[12px]"
                        >
                            {SOURCES.map((option) => (
                                <option key={option.value} value={option.value}>
                                    {option.label}
                                </option>
                            ))}
                        </select>
                    </div>

                    {events.length === 0 ? (
                        <p className="text-muted-foreground p-6 text-center text-[13px]">
                            No activity found. Team actions will appear here as they happen.
                        </p>
                    ) : (
                        <div className="overflow-x-auto">
                            <table className="w-full min-w-[760px] text-left text-[13px]">
                                <thead className="text-muted-foreground text-[11px] uppercase">
                                    <tr className="border-b">
                                        {COLUMNS.map((column) => (
                                            <th key={column.key} className="px-4 py-2 font-medium">
                                                <button
                                                    type="button"
                                                    className={
                                                        filters.sort.startsWith(`${column.key}-`)
                                                            ? 'text-foreground uppercase'
                                                            : 'hover:text-foreground uppercase'
                                                    }
                                                    onClick={() => sortBy(column.key)}
                                                >
                                                    {column.label}
                                                </button>
                                            </th>
                                        ))}
                                    </tr>
                                </thead>
                                <tbody className="divide-y">
                                    {events.map((event) => (
                                        <Fragment key={event.id}>
                                            <tr>
                                                <td className="px-4 py-3">
                                                    <div className="truncate text-[12px] font-medium">
                                                        {event.actorName}
                                                    </div>
                                                    {event.actorEmail ? (
                                                        <div className="text-muted-foreground truncate text-[11px]">
                                                            {event.actorEmail}
                                                        </div>
                                                    ) : null}
                                                    {event.actorToken ? (
                                                        <div className="text-muted-foreground truncate text-[11px]">
                                                            Token: {event.actorToken}
                                                        </div>
                                                    ) : null}
                                                </td>
                                                <td className="px-4 py-3">
                                                    <div className="font-medium">{event.activity}</div>
                                                    <div className="text-muted-foreground text-[11px]">
                                                        {event.event}
                                                    </div>
                                                    {event.changes.length > 0 ? (
                                                        <button
                                                            type="button"
                                                            className="text-primary mt-1 text-[11px] font-medium hover:underline"
                                                            aria-expanded={expanded === event.id}
                                                            onClick={() =>
                                                                setExpanded(expanded === event.id ? null : event.id)
                                                            }
                                                        >
                                                            {expanded === event.id ? 'Hide changes' : 'View changes'}
                                                        </button>
                                                    ) : null}
                                                </td>
                                                <td className="text-muted-foreground px-4 py-3 text-[12px]">
                                                    <span className="bg-muted rounded-md px-2 py-1 uppercase">
                                                        {event.source}
                                                    </span>{' '}
                                                    {event.actionName}
                                                </td>
                                                <td className="text-muted-foreground px-4 py-3 text-[11px]">
                                                    <time
                                                        dateTime={event.createdAt}
                                                        title={new Date(event.createdAt).toLocaleString()}
                                                    >
                                                        {new Date(event.createdAt).toLocaleString()}
                                                    </time>
                                                </td>
                                            </tr>
                                            {expanded === event.id ? (
                                                <tr>
                                                    <td colSpan={4} className="bg-muted/30 px-4 py-3">
                                                        <div className="text-muted-foreground grid grid-cols-[12rem_1fr_1fr] gap-4 pb-2 text-[10px] uppercase">
                                                            <span>Field</span>
                                                            <span>Previous value</span>
                                                            <span>New value</span>
                                                        </div>
                                                        {event.changes.map((change) => (
                                                            <div
                                                                key={change.field}
                                                                className="grid grid-cols-[12rem_1fr_1fr] gap-4 border-t py-2 text-[12px]"
                                                            >
                                                                <span className="font-medium">{change.field}</span>
                                                                <span className="break-words whitespace-pre-wrap">
                                                                    {change.old}
                                                                </span>
                                                                <span className="break-words whitespace-pre-wrap">
                                                                    {change.new}
                                                                </span>
                                                            </div>
                                                        ))}
                                                    </td>
                                                </tr>
                                            ) : null}
                                        </Fragment>
                                    ))}
                                </tbody>
                            </table>
                        </div>
                    )}

                    {events.length > 0 ? (
                        <TablePager
                            pagination={pagination}
                            onPage={(page) => visit({ page })}
                            onPerPage={(perPage) => visit({ perPage })}
                        />
                    ) : null}
                </section>
            </div>
        </AppShell>
    );
}
