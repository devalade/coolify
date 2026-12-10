import { router } from '@inertiajs/react';
import { useEffect, useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { Sparkline } from '@/components/u01/Sparkline';
import { cn } from '@/lib/utils';

interface Option {
    uuid: string;
    name: string;
}

interface AppOption {
    value: string;
    label: string;
    header?: boolean;
}

interface Overview {
    requests: number;
    bytesIn: number;
    bytesOut: number;
    s2xx: number;
    s3xx: number;
    s4xx: number;
    s5xx: number;
    latencyP50: number;
    latencyP95: number;
    latencyP99: number;
    uniqueVisitors: number;
}

interface Bucket {
    bucket: number;
    s2xx: number;
    s3xx: number;
    s4xx: number;
    s5xx: number;
    requests: number;
    bytesIn: number;
    bytesOut: number;
    uniqueVisitors: number;
    p95: number;
}

interface AppRow {
    uuid: string;
    name: string;
    domain: string | null;
    link: string | null;
    isService: boolean;
    requests: number;
    bandwidth: number;
}

interface HostRow {
    host: string;
    requests: number;
    bandwidth: number;
}

interface PathRow {
    path: string;
    domain: string | null;
    requests: number;
    bytesOut: number;
    s4xx: number;
    s5xx: number;
    p95: number;
}

interface BreakdownRow {
    value: string;
    requests: number;
    bytesOut: number;
}

export interface AnalyticsProps {
    shell: Shell;
    servers: Option[];
    serverOptions: Option[];
    appOptions: AppOption[];
    appGroupedOptions: AppOption[];
    range: string;
    serverUuid: string;
    appUuid: string;
    live: boolean;
    overview: Overview | null;
    latencyApproximate: boolean;
    uniquesApproximate: boolean;
    topApps: AppRow[];
    topHosts: HostRow[];
    topPaths: PathRow[];
    breakdowns: Record<string, BreakdownRow[]>;
    attribution: string | null;
    ipMode: string;
    series: Bucket[];
    eligibleDisabledServers: Option[];
    nudgeKey: string;
    chartId: string;
    scoped: boolean;
}

export default function Analytics(props: AnalyticsProps) {
    const { shell } = props;
    const [data, setData] = useState(props);
    const [live, setLive] = useState(props.live);
    const [loading, setLoading] = useState(false);

    useEffect(() => {
        setData(props);
    }, [props]);

    useEffect(() => {
        if (!live) {
            return;
        }
        const poll = () => {
            const query = new URLSearchParams({
                range: data.range,
                server: data.serverUuid,
                app: data.appUuid,
                live: '1',
            });
            void fetch(`/analytics/data?${query.toString()}`, { headers: { Accept: 'application/json' } })
                .then(async (response) => (response.ok ? ((await response.json()) as AnalyticsProps) : null))
                .then((next) => {
                    if (next && next.servers) {
                        setData((current) => ({ ...current, ...next }));
                    }
                })
                .catch(() => undefined);
        };
        poll();
        const timer = window.setInterval(poll, 60_000);

        return () => window.clearInterval(timer);
    }, [live, data.range, data.serverUuid, data.appUuid]);

    const navigate = (next: Partial<{ range: string; serverUuid: string; appUuid: string; live: boolean }>) => {
        setLoading(true);
        const query = {
            range: next.range ?? data.range,
            server: next.serverUuid ?? data.serverUuid,
            app: next.appUuid ?? data.appUuid,
            live: (next.live ?? live) ? 1 : undefined,
        };
        router.get(window.location.pathname, query, {
            preserveState: true,
            preserveScroll: true,
            onFinish: () => setLoading(false),
        });
    };

    const requests = data.overview?.requests ?? 0;
    const errors = (data.overview?.s4xx ?? 0) + (data.overview?.s5xx ?? 0);
    const errorRate = requests > 0 ? ((errors / requests) * 100).toFixed(2) : '0.00';
    const bandwidth = (data.overview?.bytesIn ?? 0) + (data.overview?.bytesOut ?? 0);

    return (
        <AppShell shell={shell} title="Analytics">
            <div className="flex w-full min-w-0 flex-col gap-6">
                <div className="flex flex-col gap-4">
                    <div>
                        <h1 className="text-[24px] leading-7 font-semibold tracking-tight">Analytics</h1>
                        <p className="text-muted-foreground mt-1 text-[13px]">
                            Requests, visitors and errors from the Sentinels of your servers.
                        </p>
                    </div>

                    <div className="flex flex-wrap items-center gap-2">
                        {!data.scoped && data.serverOptions.length > 0 ? (
                            <select
                                aria-label="Server"
                                value={data.serverUuid}
                                disabled={loading}
                                onChange={(event) => navigate({ serverUuid: event.target.value, appUuid: '' })}
                                className="bg-card h-8 w-full rounded-lg border px-2 text-[13px] sm:w-48"
                            >
                                <option value="">All servers</option>
                                {data.serverOptions.map((option) => (
                                    <option key={option.uuid} value={option.uuid}>
                                        {option.name}
                                    </option>
                                ))}
                            </select>
                        ) : null}

                        {data.appOptions.length > 0 ? (
                            <select
                                aria-label="Application or service"
                                value={data.appUuid}
                                disabled={loading}
                                onChange={(event) => navigate({ appUuid: event.target.value })}
                                className="bg-card h-8 w-full rounded-lg border px-2 text-[13px] sm:w-64"
                            >
                                <option value="">All applications and services</option>
                                {data.appGroupedOptions.map((option) =>
                                    option.header ? (
                                        <option key={option.value} value="" disabled className="font-semibold">
                                            {option.label}
                                        </option>
                                    ) : (
                                        <option key={option.value} value={option.value}>
                                            {option.label}
                                        </option>
                                    ),
                                )}
                            </select>
                        ) : null}

                        <div className="flex items-center gap-2 sm:ml-auto">
                            <select
                                aria-label="Range"
                                value={data.range}
                                disabled={loading}
                                onChange={(event) => navigate({ range: event.target.value })}
                                className="bg-card h-8 rounded-lg border px-2 text-[12px]"
                            >
                                <option value="24h">Last 24 hours</option>
                                <option value="7d">Last 7 days</option>
                                <option value="30d">Last 30 days</option>
                            </select>
                            <button
                                type="button"
                                aria-pressed={live}
                                onClick={() => {
                                    setLive(!live);
                                    navigate({ live: !live });
                                }}
                                className={cn(
                                    'h-8 rounded-lg border px-2.5 text-[12px] font-medium',
                                    live ? 'bg-primary text-primary-foreground' : 'bg-card',
                                )}
                                title="Turn live refresh on or off (updates every 60 seconds)"
                            >
                                Live
                            </button>
                        </div>
                    </div>
                </div>

                {data.eligibleDisabledServers.length > 0 ? (
                    <div role="note" className="bg-card rounded-lg border px-3 py-2 text-[12px]">
                        Traffic analytics is off on{' '}
                        {data.eligibleDisabledServers.map((server) => server.name).join(', ')}. Enable it in the
                        server&apos;s analytics settings to include their traffic.
                    </div>
                ) : null}

                {data.servers.length === 0 && data.scoped ? null : data.servers.length === 0 || !data.overview ? (
                    <div className="bg-card flex min-h-40 flex-col items-center justify-center gap-2 rounded-xl border border-dashed p-6 text-center">
                        <p className="text-[13px] font-medium">No traffic data yet</p>
                        <p className="text-muted-foreground max-w-md text-[12px]">
                            Enable traffic analytics on a server that runs the Traefik or Caddy proxy, then visit one of
                            its applications.
                        </p>
                        <a href="/servers" className="bg-card rounded-lg border px-3 py-1.5 text-[12px] font-medium">
                            View servers
                        </a>
                    </div>
                ) : (
                    <>
                        <div className="bg-muted grid grid-cols-2 gap-px overflow-hidden rounded-xl border lg:grid-cols-4 xl:grid-cols-6">
                            <Kpi
                                label="Requests"
                                value={compact(requests)}
                                spark={data.series.map((bucket) => bucket.requests)}
                                color="#3b82f6"
                            />
                            <Kpi
                                label={`Unique visitors${data.uniquesApproximate ? ' ~' : ''}`}
                                value={compact(data.overview.uniqueVisitors)}
                                spark={data.series.map((bucket) => bucket.uniqueVisitors)}
                                color="#10b981"
                            />
                            <Kpi
                                label="Bandwidth"
                                value={bytes(bandwidth)}
                                spark={data.series.map((bucket) => bucket.bytesIn + bucket.bytesOut)}
                                color="#a855f7"
                            />
                            <Kpi
                                label="Error rate"
                                value={`${errorRate}%`}
                                helper={`${compact(errors)} errors`}
                                spark={data.series.map((bucket) => bucket.s4xx + bucket.s5xx)}
                                color="#ef4444"
                            />
                            <Kpi
                                label="P50 latency"
                                value={latency(data.overview.latencyP50)}
                                spark={data.series.map((bucket) => bucket.p95)}
                                color="#f59e0b"
                            />
                            <Kpi
                                label="P95 latency"
                                value={latency(data.overview.latencyP95)}
                                helper={data.latencyApproximate ? 'summed across servers' : undefined}
                            />
                        </div>

                        <section aria-labelledby="analytics-status">
                            <h2 id="analytics-status" className="mb-2 text-[13px] font-semibold">
                                Requests over time
                            </h2>
                            <StatusChart series={data.series} />
                        </section>

                        <div className="grid gap-6 xl:grid-cols-2">
                            <section aria-labelledby="analytics-apps">
                                <h2 id="analytics-apps" className="mb-2 text-[13px] font-semibold">
                                    Applications and services
                                </h2>
                                {data.topApps.length === 0 ? (
                                    <Empty text="No application traffic recorded in this range." />
                                ) : (
                                    <div className="bg-card overflow-hidden rounded-xl border">
                                        {data.topApps.map((row) => (
                                            <div
                                                key={row.uuid}
                                                className="flex items-center gap-3 border-b px-4 py-2 text-[12px] last:border-b-0"
                                            >
                                                <div className="min-w-0 flex-1">
                                                    {row.link ? (
                                                        <a
                                                            href={row.link}
                                                            className="truncate font-medium hover:underline"
                                                        >
                                                            {row.name}
                                                        </a>
                                                    ) : (
                                                        <span className="truncate font-medium">{row.name}</span>
                                                    )}
                                                    <p className="text-muted-foreground truncate text-[10px]">
                                                        {row.domain ?? 'No domain'}
                                                        {row.isService ? ' · Service' : ''}
                                                    </p>
                                                </div>
                                                <span className="tabular-nums">{compact(row.requests)}</span>
                                                <span className="text-muted-foreground w-16 text-right text-[11px] tabular-nums">
                                                    {bytes(row.bandwidth)}
                                                </span>
                                            </div>
                                        ))}
                                    </div>
                                )}
                            </section>

                            <section aria-labelledby="analytics-hosts">
                                <h2 id="analytics-hosts" className="mb-2 text-[13px] font-semibold">
                                    Hosts
                                </h2>
                                {data.topHosts.length === 0 ? (
                                    <Empty text="No host traffic recorded in this range." />
                                ) : (
                                    <div className="bg-card overflow-hidden rounded-xl border">
                                        {data.topHosts.map((row) => (
                                            <div
                                                key={row.host || 'unknown'}
                                                className="flex items-center gap-3 border-b px-4 py-2 text-[12px] last:border-b-0"
                                            >
                                                <span className="min-w-0 flex-1 truncate font-medium">
                                                    {row.host || 'Unknown host'}
                                                </span>
                                                <span className="tabular-nums">{compact(row.requests)}</span>
                                                <span className="text-muted-foreground w-16 text-right text-[11px] tabular-nums">
                                                    {bytes(row.bandwidth)}
                                                </span>
                                            </div>
                                        ))}
                                    </div>
                                )}
                            </section>
                        </div>

                        <section aria-labelledby="analytics-paths">
                            <h2 id="analytics-paths" className="mb-2 text-[13px] font-semibold">
                                Top paths
                            </h2>
                            {data.topPaths.length === 0 ? (
                                <Empty text="No paths recorded in this range." />
                            ) : (
                                <div className="bg-card overflow-x-auto rounded-xl border">
                                    <table className="w-full text-[12px]">
                                        <thead className="bg-muted/50 text-muted-foreground text-[11px]">
                                            <tr>
                                                <th className="px-4 py-2 text-left font-medium">Path</th>
                                                <th className="px-3 py-2 text-left font-medium">Host</th>
                                                <th className="px-3 py-2 text-right font-medium">Requests</th>
                                                <th className="px-3 py-2 text-right font-medium">Errors</th>
                                                <th className="px-4 py-2 text-right font-medium">P95</th>
                                            </tr>
                                        </thead>
                                        <tbody>
                                            {data.topPaths.map((row) => (
                                                <tr key={`${row.domain}-${row.path}`} className="border-t">
                                                    <td className="max-w-md truncate px-4 py-2 font-mono text-[11px]">
                                                        {row.path}
                                                    </td>
                                                    <td className="text-muted-foreground px-3 py-2">
                                                        {row.domain ?? '-'}
                                                    </td>
                                                    <td className="px-3 py-2 text-right tabular-nums">
                                                        {compact(row.requests)}
                                                    </td>
                                                    <td
                                                        className={cn(
                                                            'px-3 py-2 text-right tabular-nums',
                                                            row.s4xx + row.s5xx > 0 ? 'text-red-500' : '',
                                                        )}
                                                    >
                                                        {compact(row.s4xx + row.s5xx)}
                                                    </td>
                                                    <td className="px-4 py-2 text-right tabular-nums">
                                                        {latency(row.p95)}
                                                    </td>
                                                </tr>
                                            ))}
                                        </tbody>
                                    </table>
                                </div>
                            )}
                        </section>

                        <div className="grid gap-6 md:grid-cols-2 xl:grid-cols-3">
                            <Breakdown title="Countries" rows={data.breakdowns.country} />
                            <Breakdown title="Browsers" rows={data.breakdowns.browser} />
                            <Breakdown title="Operating systems" rows={data.breakdowns.os} />
                            <Breakdown title="Devices" rows={deviceRows(data.breakdowns.device)} />
                            <Breakdown title="Status classes" rows={data.breakdowns.status} />
                            <Breakdown title="Cache" rows={data.breakdowns.cache} />
                            <Breakdown
                                title={data.ipMode === 'anonymized' ? 'Top networks' : 'Top IPs'}
                                rows={data.breakdowns.ip}
                            />
                            <Breakdown title="Referrers" rows={data.breakdowns.referer} />
                            <Breakdown title="User agents" rows={data.breakdowns.useragent} />
                        </div>

                        {data.attribution ? (
                            <p className="text-muted-foreground text-[11px]">Geolocation: {data.attribution}</p>
                        ) : null}
                    </>
                )}
            </div>
        </AppShell>
    );
}

function Kpi({
    label,
    value,
    helper,
    spark,
    color,
}: {
    label: string;
    value: string;
    helper?: string;
    spark?: number[];
    color?: string;
}) {
    return (
        <div className="bg-card flex flex-col px-4 py-3">
            <span className="text-muted-foreground text-[10px] font-medium tracking-wide uppercase">{label}</span>
            <span className="mt-1 text-xl font-semibold tabular-nums">{value}</span>
            {helper ? <span className="text-muted-foreground mt-0.5 text-[10px]">{helper}</span> : null}
            {spark && spark.length > 1 ? (
                <div className="mt-auto pt-2">
                    <Sparkline values={spark} color={color} label={label} />
                </div>
            ) : null}
        </div>
    );
}

function StatusChart({ series }: { series: Bucket[] }) {
    if (series.length === 0) {
        return <Empty text="No request timeline recorded in this range." />;
    }
    const max = Math.max(1, ...series.map((bucket) => bucket.requests));

    return (
        <div className="bg-card rounded-xl border p-4">
            <div className="flex h-40 items-end gap-px">
                {series.map((bucket) => {
                    const total = Math.max(1, bucket.requests);
                    const height = (total / max) * 100;
                    const classes = [
                        { value: bucket.s2xx, color: 'bg-emerald-500' },
                        { value: bucket.s3xx, color: 'bg-sky-500' },
                        { value: bucket.s4xx, color: 'bg-amber-500' },
                        { value: bucket.s5xx, color: 'bg-red-500' },
                    ];
                    return (
                        <div
                            key={bucket.bucket}
                            className="flex min-w-0 flex-1 flex-col justify-end"
                            style={{ height: '100%' }}
                            title={`${new Date(bucket.bucket).toLocaleString()}: ${bucket.requests} requests`}
                        >
                            <div
                                className="flex w-full flex-col justify-end overflow-hidden rounded-t-sm"
                                style={{ height: `${height}%` }}
                            >
                                {classes.map((part) =>
                                    part.value > 0 ? (
                                        <div
                                            key={part.color}
                                            className={part.color}
                                            style={{ height: `${(part.value / total) * 100}%` }}
                                        />
                                    ) : null,
                                )}
                            </div>
                        </div>
                    );
                })}
            </div>
            <div className="text-muted-foreground mt-3 flex flex-wrap items-center gap-3 text-[10px]">
                <Legend color="bg-emerald-500" label="2xx" />
                <Legend color="bg-sky-500" label="3xx" />
                <Legend color="bg-amber-500" label="4xx" />
                <Legend color="bg-red-500" label="5xx" />
            </div>
        </div>
    );
}

function Legend({ color, label }: { color: string; label: string }) {
    return (
        <span className="flex items-center gap-1">
            <span aria-hidden="true" className={cn('size-2 rounded-sm', color)} />
            {label}
        </span>
    );
}

function Breakdown({ title, rows }: { title: string; rows?: BreakdownRow[] }) {
    if (!rows || rows.length === 0) {
        return null;
    }

    return (
        <section>
            <h3 className="mb-2 text-[12px] font-semibold">{title}</h3>
            <div className="bg-card overflow-hidden rounded-xl border">
                {rows.slice(0, 8).map((row) => (
                    <div
                        key={`${title}-${row.value}`}
                        className="flex items-center gap-2 border-b px-3 py-1.5 text-[11px] last:border-b-0"
                    >
                        <span className="min-w-0 flex-1 truncate">
                            {row.value === '__other__' ? 'Other' : row.value || 'Unknown'}
                        </span>
                        <span className="tabular-nums">{compact(row.requests)}</span>
                    </div>
                ))}
            </div>
        </section>
    );
}

function Empty({ text }: { text: string }) {
    return (
        <div className="bg-card flex min-h-20 items-center justify-center rounded-xl border border-dashed p-4">
            <p className="text-muted-foreground text-[12px]">{text}</p>
        </div>
    );
}

function deviceRows(rows?: BreakdownRow[]): BreakdownRow[] | undefined {
    if (!rows) {
        return undefined;
    }
    const labels: Record<string, string> = { pc: 'Desktop', smartphone: 'Mobile', tablet: 'Tablet', bot: 'Bot' };

    return rows.map((row) => ({ ...row, value: labels[row.value] ?? row.value }));
}

function compact(value: number): string {
    if (value < 1000) {
        return String(value);
    }
    const units: Array<[number, string]> = [
        [1_000_000_000, 'B'],
        [1_000_000, 'M'],
        [1000, 'K'],
    ];
    for (const [divisor, suffix] of units) {
        if (value >= divisor) {
            return `${(value / divisor).toFixed(2).replace(/\.?0+$/, '')}${suffix}`;
        }
    }

    return String(value);
}

function bytes(value: number): string {
    if (!value) {
        return '0 B';
    }
    const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
    const exponent = Math.min(Math.floor(Math.log(value) / Math.log(1024)), units.length - 1);

    return `${(value / 1024 ** exponent).toFixed(2)} ${units[exponent]}`;
}

function latency(value: number): string {
    if (value >= 60_000) {
        return `${(value / 60_000).toFixed(1)} min`;
    }
    if (value >= 1000) {
        return `${(value / 1000).toFixed(1)} s`;
    }

    return `${value.toFixed(1)} ms`;
}
