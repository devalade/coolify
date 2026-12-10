import { Link, router } from '@inertiajs/react';
import { Search } from 'lucide-react';
import { useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import U24ExportMenu from '@/components/imagescan/U24ExportMenu';
import { U24SeverityBadge, U24StatusBadge } from '@/components/imagescan/U24Badges';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import TablePager from '@/components/team/TablePager';
import type { Pagination } from '@/components/team/TeamTabs';
import { buttonVariants } from '@/components/ui/button';

interface Row {
    key: string;
    name: string;
    type: string;
    link: string;
    project: string;
    environment: string;
    server: string;
    status: string;
    statusLabel: string;
    imagesLine: string;
    action: { text: string; link: boolean; muted: boolean } | null;
    checkedAt: string;
    match: {
        id: string;
        severity: string;
        package: string;
        version: string;
        state: string;
        stateLabel: string;
        fixedIn: string;
        more: number;
    } | null;
}

interface Option {
    value: string;
    label: string;
}

interface Filters {
    search: string;
    servers: string[];
    projects: string[];
    statuses: string[];
    showNotChecked: boolean;
}

interface Props {
    shell: Shell;
    rows: Row[];
    searching: boolean;
    filters: Filters;
    options: { statuses: Option[]; servers: Option[]; projects: Option[] };
    pagination: Pagination;
    notScannedLine: string;
    notCheckedToggle: string;
    hidesNotChecked: boolean;
    searchCapped: boolean;
    maxDecodedScans: number;
    serversNotScanning: number;
    hasFilters: boolean;
    hasResources: boolean;
}

function queryOf(filters: Filters, extra: Record<string, string | number> = {}) {
    const params = new URLSearchParams();
    if (filters.search !== '') {
        params.set('search', filters.search);
    }
    filters.servers.forEach((value) => params.append('servers', value));
    filters.projects.forEach((value) => params.append('projects', value));
    filters.statuses.forEach((value) => params.append('statuses', value));
    if (filters.showNotChecked) {
        params.set('showNotChecked', 'true');
    }
    Object.entries(extra).forEach(([key, value]) => params.set(key, String(value)));

    return params;
}

function FilterGroup({
    title,
    options,
    selected,
    onToggle,
}: {
    title: string;
    options: Option[];
    selected: string[];
    onToggle: (value: string) => void;
}) {
    if (options.length === 0) {
        return null;
    }

    return (
        <fieldset className="grid content-start gap-1.5">
            <legend className="text-muted-foreground mb-1 text-[10px] font-medium tracking-wide uppercase">
                {title}
            </legend>
            {options.map((option) => {
                const id = `u24-${title}-${option.value}`;

                return (
                    <div key={option.value} className="flex items-center gap-2">
                        <Checkbox
                            id={id}
                            checked={selected.includes(option.value)}
                            onCheckedChange={() => onToggle(option.value)}
                        />
                        <Label htmlFor={id} className="text-[12px] font-normal">
                            {option.label}
                        </Label>
                    </div>
                );
            })}
        </fieldset>
    );
}

function toggled(values: string[], value: string): string[] {
    return values.includes(value) ? values.filter((item) => item !== value) : [...values, value];
}

function ago(value: string): string {
    if (value === '') {
        return '';
    }
    const seconds = Math.max(0, (Date.now() - new Date(value).getTime()) / 1000);
    if (seconds < 3600) {
        return `${Math.max(1, Math.round(seconds / 60))} min ago`;
    }
    if (seconds < 86400) {
        return `${Math.round(seconds / 3600)} h ago`;
    }

    return `${Math.round(seconds / 86400)} d ago`;
}

export default function Fleet({
    shell,
    rows,
    searching,
    filters,
    options,
    pagination,
    notScannedLine,
    notCheckedToggle,
    hidesNotChecked,
    searchCapped,
    maxDecodedScans,
    serversNotScanning,
    hasFilters,
    hasResources,
}: Props) {
    const [search, setSearch] = useState(filters.search);
    const [open, setOpen] = useState(false);

    const visit = (next: Filters, extra: Record<string, string | number> = {}) => {
        const query = queryOf(next, { perPage: pagination.perPage, ...extra });
        router.get(
            `/vulnerabilities?${query.toString()}`,
            {},
            { preserveScroll: true, preserveState: true, replace: true },
        );
    };
    const activeCount = filters.statuses.length + filters.servers.length + filters.projects.length;

    return (
        <AppShell shell={shell} title="Security">
            <div className="flex flex-col gap-5">
                <div>
                    <h1 className="text-xl font-semibold tracking-tight">Security</h1>
                    <p className="text-muted-foreground mt-1 text-[13px]">
                        What each resource of your team needs, from its last image scan.
                    </p>
                </div>

                {serversNotScanning > 0 ? (
                    <Alert>
                        <AlertTitle>
                            {serversNotScanning === 1
                                ? '1 server does not scan images.'
                                : `${serversNotScanning} servers do not scan images.`}
                        </AlertTitle>
                        <AlertDescription>
                            <Link href="/servers" className="text-primary font-medium hover:underline">
                                Go to servers
                            </Link>
                        </AlertDescription>
                    </Alert>
                ) : null}

                <section className="bg-card overflow-hidden rounded-xl border">
                    <div className="flex flex-wrap items-center gap-2 border-b p-3">
                        <form
                            className="relative min-w-52 flex-1"
                            onSubmit={(event) => {
                                event.preventDefault();
                                visit({ ...filters, search }, { page: 1 });
                            }}
                        >
                            <Search
                                aria-hidden="true"
                                className="text-muted-foreground absolute top-2.5 left-2.5 size-3.5"
                            />
                            <Input
                                aria-label="Search by CVE, GHSA, or package"
                                placeholder="Search by CVE, GHSA, or package"
                                value={search}
                                onChange={(event) => setSearch(event.target.value)}
                                className="h-8 pl-8 text-[13px]"
                            />
                        </form>
                        <button
                            type="button"
                            aria-expanded={open}
                            onClick={() => setOpen(!open)}
                            className={buttonVariants({ size: 'sm', variant: 'outline' })}
                        >
                            Filters{activeCount > 0 ? ` (${activeCount})` : ''}
                        </button>
                        <U24ExportMenu
                            base="/vulnerabilities/export"
                            query={queryOf(filters).toString()}
                            count={pagination.total}
                            noun="resource"
                            formats={['csv', 'json']}
                        />
                    </div>

                    {open ? (
                        <div className="grid gap-4 border-b p-3 sm:grid-cols-3">
                            <FilterGroup
                                title="Status"
                                options={options.statuses}
                                selected={filters.statuses}
                                onToggle={(value) =>
                                    visit({ ...filters, statuses: toggled(filters.statuses, value) }, { page: 1 })
                                }
                            />
                            <FilterGroup
                                title="Server"
                                options={options.servers}
                                selected={filters.servers}
                                onToggle={(value) =>
                                    visit({ ...filters, servers: toggled(filters.servers, value) }, { page: 1 })
                                }
                            />
                            <FilterGroup
                                title="Project"
                                options={options.projects}
                                selected={filters.projects}
                                onToggle={(value) =>
                                    visit({ ...filters, projects: toggled(filters.projects, value) }, { page: 1 })
                                }
                            />
                            {activeCount > 0 ? (
                                <button
                                    type="button"
                                    className="text-primary text-left text-[12px] hover:underline"
                                    onClick={() =>
                                        visit({ ...filters, statuses: [], servers: [], projects: [] }, { page: 1 })
                                    }
                                >
                                    Reset filters
                                </button>
                            ) : null}
                        </div>
                    ) : null}

                    {rows.length === 0 ? (
                        <div className="text-muted-foreground p-8 text-center text-[13px]">
                            {searching ? (
                                <>
                                    <p className="text-foreground font-medium">
                                        No scanned image has this vulnerability or package.
                                    </p>
                                    <p>Check the ID, or search for the package name.</p>
                                </>
                            ) : hasFilters ? (
                                <>
                                    <p className="text-foreground font-medium">No matching resources</p>
                                    <p>Try other filters, or reset them.</p>
                                </>
                            ) : !hasResources ? (
                                <>
                                    <p className="text-foreground font-medium">No resources yet</p>
                                    <p>The resources of your team show here.</p>
                                </>
                            ) : hidesNotChecked ? (
                                <>
                                    <p className="text-foreground font-medium">No resource was scanned yet</p>
                                    <p>
                                        Resources that were not scanned are hidden. Coolify scans an image when it
                                        deploys or starts it on a server that scans images.
                                    </p>
                                </>
                            ) : null}
                        </div>
                    ) : (
                        <div className="overflow-x-auto">
                            <table className="w-full text-left text-[13px]">
                                <thead className="text-muted-foreground text-[11px] uppercase">
                                    <tr className="border-b">
                                        <th className="px-4 py-2 font-medium">Resource</th>
                                        <th className="px-4 py-2 font-medium">{searching ? 'Match' : 'Status'}</th>
                                        <th className="px-4 py-2 font-medium">{searching ? 'State' : 'Action'}</th>
                                        <th className="px-4 py-2 font-medium">Server</th>
                                        <th className="px-4 py-2 font-medium">Checked</th>
                                    </tr>
                                </thead>
                                <tbody>
                                    {rows.map((row) => (
                                        <tr key={row.key} className="border-b align-top last:border-b-0">
                                            <td className="min-w-56 px-4 py-2.5">
                                                <div className="flex flex-wrap items-center gap-1.5">
                                                    {row.link !== '' ? (
                                                        <Link href={row.link} className="font-medium hover:underline">
                                                            {row.name}
                                                        </Link>
                                                    ) : (
                                                        <span className="font-medium">{row.name}</span>
                                                    )}
                                                    {searching ? (
                                                        <U24StatusBadge status={row.status} label={row.statusLabel} />
                                                    ) : null}
                                                </div>
                                                <p className="text-muted-foreground text-[11px]">
                                                    {row.project} / {row.environment}
                                                </p>
                                            </td>
                                            {row.match !== null ? (
                                                <>
                                                    <td className="px-4 py-2.5">
                                                        <div className="flex flex-wrap items-center gap-1.5">
                                                            <U24SeverityBadge severity={row.match.severity} />
                                                            <span className="font-mono text-[11px]">
                                                                {row.match.id} · {row.match.package} {row.match.version}
                                                            </span>
                                                            {row.match.more > 0 ? (
                                                                <span className="text-muted-foreground text-[11px]">
                                                                    +{row.match.more} more
                                                                </span>
                                                            ) : null}
                                                        </div>
                                                    </td>
                                                    <td className="px-4 py-2.5">
                                                        {row.match.stateLabel}
                                                        {row.match.state === 'fixed' && row.match.fixedIn !== '' ? (
                                                            <span className="text-muted-foreground">
                                                                {' '}
                                                                → {row.match.fixedIn}
                                                            </span>
                                                        ) : null}
                                                    </td>
                                                </>
                                            ) : (
                                                <>
                                                    <td className="px-4 py-2.5">
                                                        <U24StatusBadge status={row.status} label={row.statusLabel} />
                                                        {row.imagesLine !== '' ? (
                                                            <p className="text-muted-foreground text-[11px] tabular-nums">
                                                                {row.imagesLine}
                                                            </p>
                                                        ) : null}
                                                    </td>
                                                    <td className="min-w-56 px-4 py-2.5">
                                                        {row.action === null ? null : row.action.link &&
                                                          row.link !== '' ? (
                                                            <Link
                                                                href={`${row.link}#security-section`}
                                                                className={`underline underline-offset-4 ${row.action.muted ? 'text-muted-foreground' : ''}`}
                                                            >
                                                                {row.action.text}
                                                            </Link>
                                                        ) : (
                                                            <span
                                                                className={
                                                                    row.action.muted ? 'text-muted-foreground' : ''
                                                                }
                                                            >
                                                                {row.action.text}
                                                            </span>
                                                        )}
                                                    </td>
                                                </>
                                            )}
                                            <td className="text-muted-foreground px-4 py-2.5 text-[12px]">
                                                {row.server}
                                            </td>
                                            <td
                                                className="text-muted-foreground px-4 py-2.5 text-[12px]"
                                                title={row.checkedAt}
                                            >
                                                {ago(row.checkedAt)}
                                            </td>
                                        </tr>
                                    ))}
                                </tbody>
                            </table>
                        </div>
                    )}

                    <TablePager
                        pagination={pagination}
                        onPage={(page) => visit(filters, { page })}
                        onPerPage={(perPage) => visit(filters, { page: 1, perPage })}
                    />

                    {searchCapped ? (
                        <p className="text-muted-foreground border-t px-4 py-2.5 text-[12px]">
                            Only the first {maxDecodedScans} images with a match were searched. Filter by server or
                            project to see the rest.
                        </p>
                    ) : null}
                    {notScannedLine !== '' ? (
                        <p className="text-muted-foreground border-t px-4 py-2.5 text-[12px]">
                            {notScannedLine}{' '}
                            {notCheckedToggle !== '' ? (
                                <button
                                    type="button"
                                    className="text-foreground font-medium underline underline-offset-4"
                                    onClick={() =>
                                        visit({ ...filters, showNotChecked: !filters.showNotChecked }, { page: 1 })
                                    }
                                >
                                    {notCheckedToggle}
                                </button>
                            ) : null}
                        </p>
                    ) : null}
                </section>
            </div>
        </AppShell>
    );
}
