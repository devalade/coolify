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

interface Point {
    time: number;
    value: number;
}

interface Row {
    uuid: string;
    name: string;
    online: boolean;
    reporting: boolean;
    cpu: number | null;
    memUsed: number | null;
    memTotal: number | null;
    diskUsed: number | null;
    diskTotal: number | null;
    diskPercent: number | null;
    load1: number | null;
    netRx: number | null;
    netTx: number | null;
    containers: number | null;
}

interface Container {
    id: string;
    server: string;
    serverUuid: string;
    cpu: number | null;
    memUsed: number | null;
    memPercent: number | null;
    diskBytes: number | null;
    net: number | null;
    name: string;
    image: string | null;
    link: string | null;
}

interface KPIs {
    serversOnline: number;
    serversReporting: number;
    serversTotal: number;
    needsAttention: number;
    cpuAvg: number;
    cpuApproximate: boolean;
    memUsed: number;
    memTotal: number;
    memPercent: number;
    diskUsed: number;
    diskTotal: number;
    diskPercent: number;
    netRx: number;
    netTx: number;
    loadBusiest: number;
    loadAvg: number;
    containers: number;
}

interface Chart {
    range: string;
    cpu: Point[];
    memory: Point[];
    disk: Point[];
    load: Point[];
    networkRx: Point[];
    networkTx: Point[];
}

export interface FleetData {
    servers: Option[];
    serverOptions: Option[];
    enableableServers: string[];
    range: string;
    server: string;
    containerMetric: string;
    kpis: KPIs;
    serverRows: Row[];
    topContainers: Container[];
    chartData: Chart;
}

interface MetricsProps extends FleetData {
    shell: Shell;
}

const ranges: Array<{ value: string; label: string }> = [
    { value: '24h', label: 'Last 24 hours' },
    { value: '7d', label: 'Last 7 days' },
    { value: '30d', label: 'Last 30 days' },
];

const containerMetrics: Array<{ value: string; label: string }> = [
    { value: 'cpu', label: 'CPU' },
    { value: 'memory', label: 'Memory' },
    { value: 'disk', label: 'Disk' },
    { value: 'network', label: 'Network' },
];

export default function Metrics(props: MetricsProps) {
    const { shell } = props;
    const [data, setData] = useState<FleetData>(props);
    const [live, setLive] = useState(false);
    const [loading, setLoading] = useState(false);

    useEffect(() => {
        setData(props);
    }, [props]);

    useEffect(() => {
        if (!live) {
            return;
        }
        const poll = () => {
            void fetch(
                `/metrics/data?range=${data.range}&server=${encodeURIComponent(data.server)}&cmetric=${data.containerMetric}`,
                {
                    headers: { Accept: 'application/json' },
                },
            )
                .then(async (response) => (response.ok ? ((await response.json()) as FleetData) : null))
                .then((next) => {
                    if (next && next.serverRows) {
                        setData(next);
                    }
                })
                .catch(() => undefined);
        };
        poll();
        const timer = window.setInterval(poll, 60_000);

        return () => window.clearInterval(timer);
    }, [live, data.range, data.server, data.containerMetric]);

    const scoped = data.server !== '';
    const reload = (next: Partial<{ range: string; server: string; containerMetric: string }>) => {
        setLoading(true);
        router.get(
            '/metrics',
            {
                range: next.range ?? data.range,
                server: next.server ?? data.server,
                cmetric: next.containerMetric ?? data.containerMetric,
            },
            { preserveState: true, preserveScroll: true, onFinish: () => setLoading(false) },
        );
    };

    const kg = (value: number) => bytes(value);
    const percent = (value: number | null | undefined) =>
        value === null || value === undefined ? '-' : `${Math.round(value)}%`;

    return (
        <AppShell shell={shell} title="Metrics">
            <div className="flex w-full min-w-0 flex-col gap-6">
                <div className="flex flex-col gap-4">
                    <div>
                        <h1 className="text-[24px] leading-7 font-semibold tracking-tight">Metrics</h1>
                        <p className="text-muted-foreground mt-1 text-[13px]">
                            Resource usage across every server, reported by Sentinel.
                        </p>
                    </div>

                    {data.servers.length > 0 ? (
                        <div className="flex flex-wrap items-center gap-2">
                            <select
                                aria-label="Server"
                                value={data.server}
                                disabled={loading}
                                onChange={(event) => reload({ server: event.target.value })}
                                className="bg-card h-8 w-full rounded-lg border px-2 text-[13px] sm:w-52"
                            >
                                <option value="">All servers</option>
                                {data.serverOptions.map((option) => (
                                    <option key={option.uuid} value={option.uuid}>
                                        {option.name}
                                    </option>
                                ))}
                            </select>

                            <div className="flex items-center gap-2 sm:ml-auto">
                                <select
                                    aria-label="Range"
                                    value={data.range}
                                    disabled={loading}
                                    onChange={(event) => reload({ range: event.target.value })}
                                    className="bg-card h-8 w-full rounded-lg border px-2 text-[13px] sm:w-44"
                                >
                                    {ranges.map((range) => (
                                        <option key={range.value} value={range.value}>
                                            {range.label}
                                        </option>
                                    ))}
                                </select>
                                <button
                                    type="button"
                                    aria-pressed={live}
                                    onClick={() => setLive((value) => !value)}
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
                    ) : null}
                </div>

                {data.servers.length === 0 ? (
                    <div className="bg-card flex min-h-40 flex-col items-center justify-center gap-3 rounded-xl border border-dashed p-6 text-center">
                        <p className="text-[13px] font-medium">No server metrics yet</p>
                        <p className="text-muted-foreground max-w-md text-[12px]">
                            {data.enableableServers.length === 0
                                ? 'Enable metrics on a server to see fleet resource usage here.'
                                : 'Enable metrics to collect CPU, memory, disk, and network history. This starts Sentinel; your applications keep running.'}
                        </p>
                        <div className="flex flex-wrap items-center justify-center gap-3">
                            {data.enableableServers.length > 0 ? (
                                <button
                                    type="button"
                                    onClick={() => router.post('/metrics/enable')}
                                    className="bg-primary text-primary-foreground rounded-lg px-3 py-1.5 text-[12px] font-medium"
                                >
                                    {data.enableableServers.length === 1
                                        ? `Enable metrics on ${limit(data.enableableServers[0], 24)}`
                                        : `Enable metrics on ${data.enableableServers.length} servers`}
                                </button>
                            ) : null}
                            <a
                                href="/servers"
                                className="bg-card rounded-lg border px-3 py-1.5 text-[12px] font-medium"
                            >
                                View servers
                            </a>
                        </div>
                    </div>
                ) : (
                    <>
                        <section aria-labelledby="metrics-overview">
                            <div className="mb-2">
                                <h2 id="metrics-overview" className="text-[13px] font-semibold">
                                    Overview
                                </h2>
                                <p className="text-muted-foreground text-[11px]">
                                    {scoped
                                        ? 'Current resource usage for the selected server.'
                                        : 'Current resource usage across the selected servers.'}
                                </p>
                            </div>
                            <div className="bg-muted grid grid-cols-2 gap-px overflow-hidden rounded-xl border sm:grid-cols-3 lg:grid-cols-6">
                                <Kpi
                                    label="Servers online"
                                    value={`${data.kpis.serversOnline}`}
                                    suffix={`/${data.kpis.serversTotal}`}
                                    helper={`${Math.max(0, data.kpis.serversReporting - data.kpis.needsAttention)} healthy${
                                        data.kpis.needsAttention > 0 ? ` · ${data.kpis.needsAttention} attention` : ''
                                    }`}
                                />
                                <Kpi
                                    label={scoped ? 'CPU' : 'Fleet CPU'}
                                    value={percent(data.kpis.cpuAvg)}
                                    suffix={data.kpis.cpuApproximate ? ' ~' : ''}
                                    spark={data.chartData.cpu.map((point) => point.value)}
                                    color="#3b82f6"
                                />
                                <Kpi
                                    label={scoped ? 'Memory' : 'Fleet memory'}
                                    value={percent(data.kpis.memPercent)}
                                    helper={`${kg(data.kpis.memUsed)} / ${kg(data.kpis.memTotal)}`}
                                    spark={data.chartData.memory.map((point) => point.value)}
                                    color="#8b5cf6"
                                />
                                <Kpi
                                    label={scoped ? 'Disk' : 'Fleet disk'}
                                    value={percent(data.kpis.diskPercent)}
                                    helper={`${kg(data.kpis.diskUsed)} / ${kg(data.kpis.diskTotal)}`}
                                    spark={data.chartData.disk.map((point) => point.value)}
                                    color="#f59e0b"
                                />
                                <Kpi
                                    label="Network"
                                    value={`${kg(data.kpis.netRx + data.kpis.netTx)}/s`}
                                    helper={`${kg(data.kpis.netRx)} rx · ${kg(data.kpis.netTx)} tx`}
                                    spark={data.chartData.networkRx.map((point) => point.value)}
                                    color="#10b981"
                                />
                                <Kpi
                                    label="Containers"
                                    value={`${data.kpis.containers}`}
                                    helper={`load ${data.kpis.loadAvg.toFixed(2)}`}
                                />
                            </div>
                        </section>

                        <section aria-labelledby="metrics-servers">
                            <h2 id="metrics-servers" className="mb-2 text-[13px] font-semibold">
                                Servers
                            </h2>
                            <div className="bg-card overflow-x-auto rounded-xl border">
                                <table className="w-full text-[12px]">
                                    <thead className="bg-muted/50 text-muted-foreground text-[11px]">
                                        <tr>
                                            <th className="px-4 py-2 text-left font-medium">Server</th>
                                            <th className="px-3 py-2 text-right font-medium">CPU</th>
                                            <th className="px-3 py-2 text-right font-medium">Memory</th>
                                            <th className="px-3 py-2 text-right font-medium">Disk</th>
                                            <th className="px-3 py-2 text-right font-medium">Load</th>
                                            <th className="px-3 py-2 text-right font-medium">Network</th>
                                            <th className="px-4 py-2 text-right font-medium">Containers</th>
                                        </tr>
                                    </thead>
                                    <tbody>
                                        {data.serverRows.map((row) => (
                                            <tr key={row.uuid} className="border-t">
                                                <td className="px-4 py-2">
                                                    <a
                                                        href={`/server/${row.uuid}`}
                                                        className="font-medium hover:underline"
                                                    >
                                                        {row.name}
                                                    </a>
                                                    <span className="text-muted-foreground ml-2 text-[11px]">
                                                        {row.reporting
                                                            ? 'reporting'
                                                            : row.online
                                                              ? 'no metrics'
                                                              : 'offline'}
                                                    </span>
                                                </td>
                                                <td
                                                    className={cn(
                                                        'px-3 py-2 text-right tabular-nums',
                                                        pressure(row.cpu, 70, 90),
                                                    )}
                                                >
                                                    {percent(row.cpu)}
                                                </td>
                                                <td className="px-3 py-2 text-right tabular-nums">
                                                    {row.memUsed === null
                                                        ? '-'
                                                        : `${kg(row.memUsed)} / ${kg(row.memTotal ?? 0)}`}
                                                </td>
                                                <td
                                                    className={cn(
                                                        'px-3 py-2 text-right tabular-nums',
                                                        pressure(row.diskPercent, 80, 90),
                                                    )}
                                                >
                                                    {percent(row.diskPercent)}
                                                </td>
                                                <td className="px-3 py-2 text-right tabular-nums">
                                                    {row.load1 === null ? '-' : row.load1.toFixed(2)}
                                                </td>
                                                <td className="px-3 py-2 text-right tabular-nums">
                                                    {row.netRx === null
                                                        ? '-'
                                                        : `${kg(row.netRx)} / ${kg(row.netTx ?? 0)}`}
                                                </td>
                                                <td className="px-4 py-2 text-right tabular-nums">
                                                    {row.containers ?? '-'}
                                                </td>
                                            </tr>
                                        ))}
                                    </tbody>
                                </table>
                            </div>
                        </section>

                        <section aria-labelledby="metrics-containers">
                            <div className="mb-2 flex items-center justify-between gap-3">
                                <h2 id="metrics-containers" className="text-[13px] font-semibold">
                                    Busiest containers
                                </h2>
                                <select
                                    aria-label="Container metric"
                                    value={data.containerMetric}
                                    disabled={loading}
                                    onChange={(event) => reload({ containerMetric: event.target.value })}
                                    className="bg-card h-8 rounded-lg border px-2 text-[12px]"
                                >
                                    {containerMetrics.map((metric) => (
                                        <option key={metric.value} value={metric.value}>
                                            {metric.label}
                                        </option>
                                    ))}
                                </select>
                            </div>
                            {data.topContainers.length === 0 ? (
                                <p className="text-muted-foreground rounded-xl border border-dashed p-4 text-[12px]">
                                    No container usage reported yet.
                                </p>
                            ) : (
                                <div className="bg-card overflow-x-auto rounded-xl border">
                                    <table className="w-full text-[12px]">
                                        <thead className="bg-muted/50 text-muted-foreground text-[11px]">
                                            <tr>
                                                <th className="px-4 py-2 text-left font-medium">Container</th>
                                                <th className="px-3 py-2 text-left font-medium">Server</th>
                                                <th className="px-3 py-2 text-right font-medium">CPU</th>
                                                <th className="px-3 py-2 text-right font-medium">Memory</th>
                                                <th className="px-3 py-2 text-right font-medium">Disk</th>
                                                <th className="px-4 py-2 text-right font-medium">Network</th>
                                            </tr>
                                        </thead>
                                        <tbody>
                                            {data.topContainers.map((container) => (
                                                <tr
                                                    key={`${container.serverUuid}-${container.id}`}
                                                    className="border-t"
                                                >
                                                    <td className="px-4 py-2">
                                                        {container.link ? (
                                                            <a
                                                                href={container.link}
                                                                className="font-medium hover:underline"
                                                            >
                                                                {container.name}
                                                            </a>
                                                        ) : (
                                                            <span className="font-medium">{container.name}</span>
                                                        )}
                                                        {container.image ? (
                                                            <p className="text-muted-foreground truncate text-[10px]">
                                                                {container.image}
                                                            </p>
                                                        ) : null}
                                                    </td>
                                                    <td className="px-3 py-2">{container.server}</td>
                                                    <td className="px-3 py-2 text-right tabular-nums">
                                                        {percent(container.cpu)}
                                                    </td>
                                                    <td className="px-3 py-2 text-right tabular-nums">
                                                        {container.memUsed === null ? '-' : kg(container.memUsed)}
                                                    </td>
                                                    <td className="px-3 py-2 text-right tabular-nums">
                                                        {container.diskBytes === null ? '-' : kg(container.diskBytes)}
                                                    </td>
                                                    <td className="px-4 py-2 text-right tabular-nums">
                                                        {container.net === null ? '-' : `${kg(container.net)}/s`}
                                                    </td>
                                                </tr>
                                            ))}
                                        </tbody>
                                    </table>
                                </div>
                            )}
                        </section>
                    </>
                )}
            </div>
        </AppShell>
    );
}

function Kpi({
    label,
    value,
    suffix,
    helper,
    spark,
    color,
}: {
    label: string;
    value: string;
    suffix?: string;
    helper?: string;
    spark?: number[];
    color?: string;
}) {
    return (
        <div className="bg-card flex flex-col px-4 py-3">
            <span className="text-muted-foreground text-[10px] font-medium tracking-wide uppercase">{label}</span>
            <span className="mt-1 text-xl font-semibold tabular-nums">
                {value}
                {suffix ? <span className="text-muted-foreground text-sm">{suffix}</span> : null}
            </span>
            {helper ? <span className="text-muted-foreground mt-0.5 text-[10px]">{helper}</span> : null}
            {spark && spark.length > 1 ? (
                <div className="mt-auto pt-2">
                    <Sparkline values={spark} color={color} label={label} />
                </div>
            ) : null}
        </div>
    );
}

function pressure(value: number | null | undefined, warn: number, fail: number): string {
    if (value === null || value === undefined) {
        return '';
    }
    if (value >= fail) {
        return 'text-red-500';
    }
    if (value >= warn) {
        return 'text-orange-500';
    }

    return '';
}

function bytes(value: number | null): string {
    if (!value) {
        return '0 B';
    }
    const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
    const exponent = Math.min(Math.floor(Math.log(value) / Math.log(1024)), units.length - 1);

    return `${(value / 1024 ** exponent).toFixed(2)} ${units[exponent]}`;
}

function limit(value: string, length: number): string {
    return value.length > length ? `${value.slice(0, length)}...` : value;
}
