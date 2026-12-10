import { Link } from '@inertiajs/react';
import { useEffect, useState } from 'react';

import { U04Select } from '@/components/application/ApplicationShell';
import { Sparkline } from '@/components/u01/Sparkline';
import { cn } from '@/lib/utils';

import { getJSON } from './u11-http';
import type { U11BreakdownRow, U11Bucket, U11TrafficPage, U11TrafficState } from './u11-types';

const ranges = [
    { value: '24h', label: 'Last 24 hours' },
    { value: '7d', label: 'Last 7 days' },
    { value: '30d', label: 'Last 30 days' },
];

const breakdownTitles: [string, string][] = [
    ['country', 'Countries'],
    ['referer', 'Referrers'],
    ['browser', 'Browsers'],
    ['os', 'Operating systems'],
    ['device', 'Devices'],
    ['protocol', 'Protocols'],
    ['status', 'Status codes'],
    ['cache', 'Cache'],
];

/**
 * The traffic tab of an application or a service, ported from
 * App\Livewire\Project\Shared\ResourceTrafficAnalytics: the requests, errors,
 * bandwidth, visitors and latency that Sentinel recorded for the resource, the
 * status timeline, the top paths and the breakdowns. Realtime refresh runs every
 * minute, the cache lifetime of the Sentinel client.
 */
export default function U11TrafficPanel({ traffic }: { traffic: U11TrafficPage }) {
    const [range, setRange] = useState(traffic.range);
    const [live, setLive] = useState(false);
    const [state, setState] = useState<U11TrafficState | null>(null);

    useEffect(() => {
        if (!traffic.enabled) {
            return;
        }
        const controller = new AbortController();
        const load = () =>
            void getJSON<U11TrafficState>(`${traffic.base}/analytics/data?range=${range}`, controller.signal).then(
                (result) => {
                    if (!controller.signal.aborted && result.data) {
                        setState(result.data);
                    }
                },
            );
        load();
        if (!live) {
            return () => controller.abort();
        }
        const timer = window.setInterval(load, 60_000);

        return () => {
            controller.abort();
            window.clearInterval(timer);
        };
    }, [traffic.base, traffic.enabled, range, live]);

    if (!traffic.enabled) {
        return (
            <section className="bg-card flex flex-col items-start gap-2 rounded-xl border p-4 shadow-sm">
                <h2 className="text-[13px] font-semibold">Traffic analytics are not enabled</h2>
                <p className="text-muted-foreground text-[12px] leading-5">
                    Turn on traffic analytics for the server of this resource to see its requests, visitors and errors.
                </p>
                {traffic.serverUuid !== '' ? (
                    <Link
                        href={`/server/${traffic.serverUuid}/analytics`}
                        className="text-[12px] underline underline-offset-2"
                    >
                        Server analytics settings
                    </Link>
                ) : null}
            </section>
        );
    }

    const overview = state?.overview ?? null;
    const requests = overview?.requests ?? 0;
    const errors = (overview?.s4xx ?? 0) + (overview?.s5xx ?? 0);
    const errorRate = requests > 0 ? ((errors / requests) * 100).toFixed(2) : '0.00';
    const series = state?.series ?? [];

    return (
        <div className="flex flex-col gap-5">
            <section className="bg-card flex flex-wrap items-end justify-between gap-3 rounded-xl border p-3 shadow-sm">
                <div className="w-full sm:w-56">
                    <U04Select
                        name="range"
                        label="Time range"
                        defaultValue={range}
                        options={ranges}
                        onChange={setRange}
                    />
                </div>
                <label className="flex items-center gap-2 text-[12px]">
                    <input type="checkbox" checked={live} onChange={(event) => setLive(event.target.checked)} />
                    Live refresh
                </label>
            </section>

            {state === null ? <Empty text="Loading traffic…" /> : null}
            {state?.error ? <p className="text-destructive text-[12px]">{state.error}</p> : null}
            {state !== null && overview === null && !state.error ? (
                <Empty text="No traffic was recorded for this resource in this range." />
            ) : null}

            {overview ? (
                <>
                    <div className="bg-border grid grid-cols-2 gap-px overflow-hidden rounded-xl border lg:grid-cols-5">
                        <Kpi
                            label="Requests"
                            value={compact(requests)}
                            spark={series.map((bucket) => bucket.requests)}
                        />
                        <Kpi
                            label="Error rate"
                            value={`${errorRate}%`}
                            helper={`${compact(errors)} errors`}
                            spark={series.map((bucket) => bucket.s4xx + bucket.s5xx)}
                        />
                        <Kpi
                            label="Bandwidth"
                            value={bytes(overview.bytesIn + overview.bytesOut)}
                            spark={series.map((bucket) => bucket.bytesIn + bucket.bytesOut)}
                        />
                        <Kpi
                            label="Visitors"
                            value={`${state?.uniquesApproximate ? '~' : ''}${compact(overview.uniqueVisitors)}`}
                            spark={series.map((bucket) => bucket.uniqueVisitors)}
                        />
                        <Kpi
                            label="Latency p95"
                            value={`${state?.latencyApproximate ? '~' : ''}${latency(overview.latencyP95)}`}
                            helper={`p50 ${latency(overview.latencyP50)}`}
                            spark={series.map((bucket) => bucket.p95)}
                        />
                    </div>

                    <StatusChart series={series} />

                    <section className="bg-card rounded-xl border p-4 shadow-sm">
                        <h2 className="text-[13px] font-semibold">Top paths</h2>
                        {state && state.topPaths.length > 0 ? (
                            <div className="mt-3 overflow-x-auto">
                                <table className="w-full text-left text-[12px]">
                                    <thead className="text-muted-foreground text-[10px] uppercase">
                                        <tr>
                                            <th className="py-1 pr-3 font-medium">Path</th>
                                            <th className="py-1 pr-3 text-right font-medium">Requests</th>
                                            <th className="py-1 pr-3 text-right font-medium">4xx</th>
                                            <th className="py-1 pr-3 text-right font-medium">5xx</th>
                                            <th className="py-1 text-right font-medium">p95</th>
                                        </tr>
                                    </thead>
                                    <tbody>
                                        {state.topPaths.map((row) => (
                                            <tr key={`${row.domain ?? ''}${row.path}`} className="border-t">
                                                <td
                                                    className="max-w-[24rem] truncate py-1.5 pr-3 font-mono"
                                                    title={row.path}
                                                >
                                                    {row.domain ? (
                                                        <span className="text-muted-foreground">{row.domain}</span>
                                                    ) : null}
                                                    {row.path}
                                                </td>
                                                <td className="py-1.5 pr-3 text-right tabular-nums">
                                                    {compact(row.requests)}
                                                </td>
                                                <td className="py-1.5 pr-3 text-right tabular-nums">
                                                    {compact(row.s4xx)}
                                                </td>
                                                <td className="py-1.5 pr-3 text-right tabular-nums">
                                                    {compact(row.s5xx)}
                                                </td>
                                                <td className="py-1.5 text-right tabular-nums">{latency(row.p95)}</td>
                                            </tr>
                                        ))}
                                    </tbody>
                                </table>
                            </div>
                        ) : (
                            <Empty text="No paths recorded in this range." />
                        )}
                    </section>

                    <div className="grid gap-5 md:grid-cols-2">
                        {breakdownTitles.map(([key, title]) => (
                            <Breakdown key={key} title={title} rows={rowsFor(key, state?.breakdowns[key])} />
                        ))}
                        {state?.ipMode !== 'off' ? (
                            <Breakdown
                                title={state?.ipMode === 'anonymized' ? 'Top networks' : 'Top IPs'}
                                rows={state?.breakdowns.ip}
                            />
                        ) : null}
                    </div>
                    {state?.attribution ? (
                        <p className="text-muted-foreground text-[11px]">{state.attribution}</p>
                    ) : null}
                </>
            ) : null}
        </div>
    );
}

function rowsFor(key: string, rows?: U11BreakdownRow[]): U11BreakdownRow[] | undefined {
    if (key !== 'device' || !rows) {
        return rows;
    }
    const labels: Record<string, string> = {
        pc: 'Desktop',
        smartphone: 'Mobile',
        tablet: 'Tablet',
        bot: 'Bot',
        __other__: 'Other',
    };

    return rows.map((row) => ({ ...row, value: labels[row.value] ?? row.value }));
}

function Kpi({ label, value, helper, spark }: { label: string; value: string; helper?: string; spark?: number[] }) {
    return (
        <div className="bg-card flex flex-col px-4 py-3">
            <span className="text-muted-foreground text-[10px] font-medium tracking-wide uppercase">{label}</span>
            <span className="mt-1 text-xl font-semibold tabular-nums">{value}</span>
            {helper ? <span className="text-muted-foreground mt-0.5 text-[10px]">{helper}</span> : null}
            {spark && spark.length > 1 ? (
                <div className="mt-auto pt-2">
                    <Sparkline values={spark} label={label} />
                </div>
            ) : null}
        </div>
    );
}

function StatusChart({ series }: { series: U11Bucket[] }) {
    if (series.length === 0) {
        return <Empty text="No request timeline recorded in this range." />;
    }
    const max = Math.max(1, ...series.map((bucket) => bucket.requests));

    return (
        <section className="bg-card rounded-xl border p-4 shadow-sm">
            <h2 className="text-[13px] font-semibold">Requests by status</h2>
            <div className="mt-3 flex h-40 items-end gap-px">
                {series.map((bucket) => {
                    const total = Math.max(1, bucket.requests);
                    const parts = [
                        { value: bucket.s2xx, color: 'bg-emerald-500' },
                        { value: bucket.s3xx, color: 'bg-sky-500' },
                        { value: bucket.s4xx, color: 'bg-amber-500' },
                        { value: bucket.s5xx, color: 'bg-red-500' },
                    ];

                    return (
                        <div
                            key={bucket.bucket}
                            className="flex h-full min-w-0 flex-1 flex-col justify-end"
                            title={`${new Date(bucket.bucket).toLocaleString()}: ${bucket.requests} requests`}
                        >
                            <div
                                className="flex w-full flex-col justify-end overflow-hidden rounded-t-sm"
                                style={{ height: `${(total / max) * 100}%` }}
                            >
                                {parts.map((part) =>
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
        </section>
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

function Breakdown({ title, rows }: { title: string; rows?: U11BreakdownRow[] }) {
    const total = (rows ?? []).reduce((sum, row) => sum + row.requests, 0);

    return (
        <section className="bg-card rounded-xl border p-4 shadow-sm">
            <h2 className="text-[13px] font-semibold">{title}</h2>
            {rows && rows.length > 0 ? (
                <ul className="mt-3 flex flex-col gap-1.5">
                    {rows.slice(0, 8).map((row) => (
                        <li key={row.value} className="flex items-center justify-between gap-3 text-[12px]">
                            <span className="truncate">
                                {row.value === '__other__' ? 'Other' : row.value || 'Unknown'}
                            </span>
                            <span className="text-muted-foreground tabular-nums">
                                {compact(row.requests)} · {total > 0 ? Math.round((row.requests / total) * 100) : 0}%
                            </span>
                        </li>
                    ))}
                </ul>
            ) : (
                <Empty text="No data in this range." />
            )}
        </section>
    );
}

function Empty({ text }: { text: string }) {
    return <p className="text-muted-foreground py-3 text-[12px]">{text}</p>;
}

function compact(value: number): string {
    if (value < 1000) {
        return String(value);
    }
    const units: [number, string][] = [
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
