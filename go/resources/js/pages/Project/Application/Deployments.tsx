import { Link, router } from '@inertiajs/react';
import { ArrowDown, ArrowUp, Search, X } from 'lucide-react';
import { useState } from 'react';

import U05Shell, { StatusDot, U05Empty, U05FlushSection } from '@/components/application/U05Shell';
import type { ApplicationScreen, DeploymentList, DeploymentOption } from '@/components/application/u05-types';
import type { Shell } from '@/components/app-shell/types';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';

interface DeploymentsProps {
    shell: Shell;
    screen: ApplicationScreen;
    deployments: DeploymentList;
}

export default function ApplicationDeployments({ screen, deployments }: DeploymentsProps) {
    const base = `/project/${screen.project.uuid}/environment/${screen.environment.uuid}/application/${screen.application.uuid}`;
    const [search, setSearch] = useState(deployments.search);
    const [filters, setFilters] = useState<string[]>(deployments.filters);

    const visit = (next: { search?: string; filters?: string[]; pullRequestId?: number | null; sort?: string; page?: number }) => {
        const chosenFilters = next.filters ?? filters;
        const params: Record<string, string> = {};
        const nextSearch = next.search ?? search;
        if (nextSearch.trim() !== '') {
            params.search = nextSearch.trim();
        }
        if (chosenFilters.length > 0) {
            params.filters = chosenFilters.join(',');
        }
        const pullRequestId = next.pullRequestId === undefined ? deployments.pullRequestId : next.pullRequestId;
        if (pullRequestId !== null) {
            params.pull_request_id = String(pullRequestId);
        }
        const sort = next.sort ?? deployments.sort;
        if (sort !== 'newest') {
            params.sort = sort;
        }
        if (next.page !== undefined && next.page > 1) {
            params.page = String(next.page);
        }
        if (deployments.perPage !== 10) {
            params.per_page = String(deployments.perPage);
        }
        router.get(`${base}/deployment`, params, { preserveState: true, preserveScroll: true });
    };

    const toggleFilter = (value: string) => {
        const next = filters.includes(value) ? filters.filter((filter) => filter !== value) : [...filters, value];
        setFilters(next);
        visit({ filters: next, pullRequestId: null, page: 1 });
    };

    const groups: { title: string; options: DeploymentOption[] }[] = [
        { title: 'Status', options: deployments.statuses },
        { title: 'Source', options: deployments.sources },
        { title: 'Server', options: deployments.servers },
    ];
    const activeCount = filters.length + (deployments.pullRequestId !== null ? 1 : 0);

    return (
        <U05Shell screen={screen} active="deployment">
            <U05FlushSection
                title="Deployment history"
                description="Search, filter, and open a deployment to inspect its build logs."
                actions={
                    <div className="flex flex-wrap items-center gap-2">
                        {deployments.pullRequests.length > 1 ? (
                            <PullRequestFilter
                                deployments={deployments}
                                onChoose={(value) => visit({ pullRequestId: value === '' ? null : Number(value), filters: [], page: 1 })}
                            />
                        ) : null}
                        <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            onClick={() => visit({ sort: deployments.sort === 'newest' ? 'oldest' : 'newest', page: 1 })}
                        >
                            {deployments.sort === 'newest' ? <ArrowDown aria-hidden="true" /> : <ArrowUp aria-hidden="true" />}
                            {deployments.sort === 'newest' ? 'Newest first' : 'Oldest first'}
                        </Button>
                    </div>
                }
            >
                <div className="flex flex-col gap-3 border-b p-3">
                    <div className="flex flex-wrap items-center gap-2">
                        <form
                            className="relative min-w-56 flex-1"
                            onSubmit={(event) => {
                                event.preventDefault();
                                visit({ search, page: 1 });
                            }}
                        >
                            <Search
                                aria-hidden="true"
                                className="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2"
                            />
                            <input
                                type="search"
                                aria-label="Search deployments"
                                placeholder="Search deployments"
                                value={search}
                                onChange={(event) => setSearch(event.target.value)}
                                className="border-input bg-background h-8 w-full rounded-lg border pr-3 pl-8 text-[13px] shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]"
                            />
                        </form>
                        {activeCount > 0 ? (
                            <Button
                                type="button"
                                variant="ghost"
                                size="sm"
                                onClick={() => {
                                    setFilters([]);
                                    visit({ filters: [], pullRequestId: null, search: '', page: 1 });
                                }}
                            >
                                <X aria-hidden="true" />
                                Clear filters
                            </Button>
                        ) : null}
                    </div>
                    <div className="flex flex-wrap gap-x-6 gap-y-2">
                        {groups.map((group) =>
                            group.options.length > 0 ? (
                                <div key={group.title} className="flex flex-wrap items-center gap-1.5">
                                    <span className="text-muted-foreground text-[10px] font-medium tracking-wider uppercase">
                                        {group.title}
                                    </span>
                                    {group.options.map((option) => (
                                        <button
                                            key={option.value}
                                            type="button"
                                            role="option"
                                            aria-selected={filters.includes(option.value)}
                                            onClick={() => toggleFilter(option.value)}
                                            className={cn(
                                                'hover:bg-accent rounded-full border px-2 py-0.5 text-[11px] transition-colors',
                                                filters.includes(option.value) && 'bg-accent font-medium',
                                            )}
                                        >
                                            {option.label}
                                        </button>
                                    ))}
                                </div>
                            ) : null,
                        )}
                    </div>
                </div>

                {deployments.rows.length === 0 ? (
                    <U05Empty
                        title="No deployments found"
                        description={
                            deployments.search !== '' || activeCount > 0
                                ? 'No deployments match the current search and filters.'
                                : 'Deploy the application to create its first deployment record.'
                        }
                    />
                ) : (
                    <div className="overflow-x-auto">
                        <table className="w-full text-left text-[13px]">
                            <thead className="text-muted-foreground border-b text-[11px]">
                                <tr>
                                    <th className="px-3 py-2 font-medium">Status</th>
                                    <th className="px-3 py-2 font-medium">Source</th>
                                    <th className="px-3 py-2 font-medium">Commit</th>
                                    <th className="px-3 py-2 font-medium">Started</th>
                                    <th className="px-3 py-2 font-medium">Duration</th>
                                    <th className="px-3 py-2 font-medium">Server</th>
                                </tr>
                            </thead>
                            <tbody>
                                {deployments.rows.map((row) => {
                                    const href = `${base}/deployment/${row.uuid}`;

                                    return (
                                        <tr key={row.uuid} className="hover:bg-accent/40 border-b last:border-b-0">
                                            <td className="px-3 py-2">
                                                <StatusDot status={row.statusLabel} type={row.statusType} />
                                            </td>
                                            <td className="px-3 py-2 whitespace-nowrap">{row.sourceLabel}</td>
                                            <td className="max-w-[26rem] px-3 py-2">
                                                {row.commit === '' ? (
                                                    <span className="text-muted-foreground">-</span>
                                                ) : (
                                                    <span className="flex min-w-0 items-center gap-2">
                                                        {row.commitUrl ? (
                                                            <a
                                                                href={row.commitUrl}
                                                                target="_blank"
                                                                rel="noopener noreferrer"
                                                                className="shrink-0 font-mono text-xs underline underline-offset-2"
                                                            >
                                                                {row.commitShort}
                                                            </a>
                                                        ) : (
                                                            <span className="shrink-0 font-mono text-xs">{row.commitShort}</span>
                                                        )}
                                                        {row.commitMessage ? (
                                                            <Link href={href} className="text-muted-foreground truncate" title={row.commitMessage}>
                                                                {row.commitMessage}
                                                            </Link>
                                                        ) : null}
                                                    </span>
                                                )}
                                            </td>
                                            <td className="text-muted-foreground px-3 py-2 whitespace-nowrap">{timeAgo(row.createdAt)}</td>
                                            <td className="px-3 py-2 tabular-nums">
                                                <Link href={href}>{row.duration}</Link>
                                            </td>
                                            <td className="px-3 py-2">{row.serverName || '-'}</td>
                                        </tr>
                                    );
                                })}
                            </tbody>
                        </table>
                    </div>
                )}

                <div className="text-muted-foreground flex flex-wrap items-center justify-between gap-2 border-t px-3 py-2 text-[11px]">
                    <span>
                        Showing {deployments.firstRow}-{deployments.lastRow} of {deployments.count}
                    </span>
                    <div className="flex items-center gap-1">
                        <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            disabled={deployments.page <= 1}
                            onClick={() => visit({ page: deployments.page - 1 })}
                        >
                            Previous
                        </Button>
                        <span className="px-2">
                            Page {deployments.page} of {deployments.lastPage}
                        </span>
                        <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            disabled={deployments.page >= deployments.lastPage}
                            onClick={() => visit({ page: deployments.page + 1 })}
                        >
                            Next
                        </Button>
                    </div>
                </div>
            </U05FlushSection>
        </U05Shell>
    );
}

function PullRequestFilter({
    deployments,
    onChoose,
}: {
    deployments: DeploymentList;
    onChoose: (value: string) => void;
}) {
    const [open, setOpen] = useState(false);

    return (
        <div className="relative">
            <Button type="button" variant="outline" size="sm" onClick={() => setOpen((current) => !current)}>
                {deployments.pullRequestId !== null ? `Pull request #${deployments.pullRequestId}` : 'Pull request'}
            </Button>
            {open ? (
                <div role="listbox" aria-label="Pull request" className="bg-popover absolute right-0 z-50 mt-1 flex w-52 flex-col rounded-lg border p-1 shadow-md">
                    {deployments.pullRequests.map((option) => (
                        <button
                            key={option.value}
                            type="button"
                            role="option"
                            aria-selected={(deployments.pullRequestId === null ? '' : String(deployments.pullRequestId)) === option.value}
                            onClick={() => {
                                setOpen(false);
                                onChoose(option.value);
                            }}
                            className="hover:bg-accent rounded-md px-2 py-1.5 text-left text-[13px]"
                        >
                            {option.label}
                        </button>
                    ))}
                </div>
            ) : null}
        </div>
    );
}

export function timeAgo(value: string | null): string {
    if (!value) {
        return '-';
    }
    const date = new Date(value);
    const seconds = Math.round((date.getTime() - Date.now()) / 1000);
    const formatter = new Intl.RelativeTimeFormat(undefined, { numeric: 'auto' });
    const units: [Intl.RelativeTimeFormatUnit, number][] = [
        ['year', 31_536_000],
        ['month', 2_592_000],
        ['day', 86_400],
        ['hour', 3_600],
        ['minute', 60],
    ];
    for (const [unit, size] of units) {
        if (Math.abs(seconds) >= size) {
            return formatter.format(Math.round(seconds / size), unit);
        }
    }

    return formatter.format(seconds, 'second');
}
