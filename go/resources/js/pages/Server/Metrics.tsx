import { router, useForm } from '@inertiajs/react';
import { useEffect, useMemo, useRef, useState } from 'react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import ServerShell from '@/components/server/ServerShell';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

interface MetricsSettings {
    refreshRateSeconds: number;
    historyDays: number;
    pushIntervalSeconds: number;
}

interface Series {
    cpuSeries: [number, number][];
    memorySeries: [number, number][];
    diskSeries: [number, number][];
    loadSeries: [number, number][];
    networkRxSeries: [number, number][];
    networkTxSeries: [number, number][];
    unavailable: boolean;
}

interface MetricsProps {
    shell: Shell;
    server: ServerSummary;
    canManage: boolean;
    enabled: boolean;
    sentinel: boolean;
    interval: number;
    live: boolean;
    settings: MetricsSettings;
}

const ranges = [
    { value: 5, label: 'Last 5 minutes' },
    { value: 10, label: 'Last 10 minutes' },
    { value: 30, label: 'Last 30 minutes' },
    { value: 60, label: 'Last hour' },
    { value: 720, label: 'Last 12 hours' },
    { value: 10080, label: 'Last week' },
    { value: 43200, label: 'Last 30 days' },
];

const emptySeries: Series = {
    cpuSeries: [],
    memorySeries: [],
    diskSeries: [],
    loadSeries: [],
    networkRxSeries: [],
    networkTxSeries: [],
    unavailable: false,
};

const formatValue = (value: number, kind: 'percent' | 'bytes' | 'number') => {
    if (kind === 'bytes') {
        const units = ['B', 'KB', 'MB', 'GB', 'TB'];
        let amount = value;
        let unit = 0;
        while (amount >= 1024 && unit < units.length - 1) {
            amount /= 1024;
            unit++;
        }

        return `${Number(amount.toFixed(unit === 0 ? 0 : 2))} ${units[unit]}/s`;
    }
    if (kind === 'percent') {
        return `${Number(value.toFixed(1))}%`;
    }

    return Number(value.toFixed(2)).toLocaleString();
};

function Chart({
    title,
    description,
    lines,
    kind,
}: {
    title: string;
    description: string;
    lines: { name: string; color: string; points: [number, number][] }[];
    kind: 'percent' | 'bytes' | 'number';
}) {
    const width = 640;
    const height = 180;
    const all = lines.flatMap((line) => line.points.map((point) => point[1]));
    const maximum = all.length > 0 ? Math.max(1, ...all) * 1.2 : 1;
    const minimum = 0;

    const paths = lines.map((line) => {
        if (line.points.length === 0) {
            return { ...line, path: '' };
        }
        const bytes = line.points
            .map((point, index) => {
                const x = line.points.length === 1 ? 0 : (index / (line.points.length - 1)) * width;
                const y = height - ((point[1] - minimum) / (maximum - minimum)) * height;

                return `${index === 0 ? 'M' : 'L'}${x.toFixed(1)},${y.toFixed(1)}`;
            })
            .join(' ');

        return { ...line, path: bytes };
    });
    const last = lines.map((line) => {
        const point = line.points.at(-1);

        return point ? `${line.name} ${formatValue(point[1], kind)}` : '';
    });

    return (
        <SettingsSection title={title} description={description}>
            <div className="flex flex-wrap items-center gap-3 text-[11px]">
                {lines.map((line) => (
                    <span key={line.name} className="inline-flex items-center gap-1.5">
                        <span aria-hidden="true" className="size-2 rounded-full" style={{ background: line.color }} />
                        {line.name}
                    </span>
                ))}
                <span className="text-muted-foreground">{last.filter(Boolean).join(' · ')}</span>
            </div>
            <svg
                role="img"
                aria-label={`${title} chart`}
                viewBox={`0 0 ${width} ${height}`}
                className="mt-3 h-44 w-full"
                preserveAspectRatio="none"
            >
                {lines.map((line) => (
                    <path
                        key={line.name}
                        d={paths.find((entry) => entry.name === line.name)?.path ?? ''}
                        fill="none"
                        stroke={line.color}
                        strokeWidth="2"
                        vectorEffect="non-scaling-stroke"
                    />
                ))}
            </svg>
            {all.length === 0 ? (
                <p className="text-muted-foreground text-[11px]">No {title.toLowerCase()} data yet.</p>
            ) : null}
        </SettingsSection>
    );
}

export default function ServerMetrics({
    shell,
    server,
    canManage,
    enabled,
    sentinel,
    interval,
    live,
    settings,
}: MetricsProps) {
    const form = useForm<MetricsSettings>(settings);
    const [range, setRange] = useState(interval);
    const [isLive, setIsLive] = useState(live);
    const [series, setSeries] = useState<Series>(emptySeries);
    const [loading, setLoading] = useState(false);
    const timer = useRef<ReturnType<typeof setInterval> | null>(null);

    const fetchSeries = useMemo(
        () => async () => {
            if (!enabled) {
                return;
            }
            setLoading(true);
            try {
                const response = await fetch(`/server/${server.uuid}/metrics/data?interval=${range}`, {
                    headers: { Accept: 'application/json' },
                    credentials: 'same-origin',
                });
                if (response.ok) {
                    setSeries((await response.json()) as Series);
                }
            } finally {
                setLoading(false);
            }
        },
        [enabled, range, server.uuid],
    );

    useEffect(() => {
        void fetchSeries();
        if (!enabled || !isLive) {
            return;
        }
        const seconds = range <= 60 ? 5 : 60;
        timer.current = setInterval(() => void fetchSeries(), seconds * 1000);

        return () => {
            if (timer.current) {
                clearInterval(timer.current);
            }
        };
    }, [enabled, isLive, range, fetchSeries]);

    const saveSettings = () => {
        form.post(`/server/${server.uuid}/metrics/settings`, { preserveScroll: true });
    };

    return (
        <ServerShell shell={shell} server={server} active="metrics">
            {!enabled ? (
                <SettingsSection
                    title="Metrics"
                    description="Inspect recent CPU and memory usage reported by Sentinel."
                >
                    <p className="text-muted-foreground text-[12px]">
                        {sentinel
                            ? 'Metrics are disabled. Enable metrics to begin collecting CPU and memory history for this server.'
                            : 'Sentinel metrics are unavailable on build and Swarm servers.'}
                    </p>
                    {sentinel && canManage ? (
                        <Button
                            className="mt-3"
                            onClick={() =>
                                router.post(`/server/${server.uuid}/metrics/toggle`, {}, { preserveScroll: true })
                            }
                        >
                            Enable metrics
                        </Button>
                    ) : null}
                </SettingsSection>
            ) : (
                <>
                    <SettingsSection
                        title="Metrics"
                        description="Inspect recent CPU and memory usage reported by Sentinel."
                        actions={
                            <div className="flex items-center gap-2">
                                <label className="flex items-center gap-2 text-[12px]">
                                    <input
                                        type="checkbox"
                                        checked={isLive}
                                        onChange={(event) => setIsLive(event.target.checked)}
                                    />
                                    Live
                                </label>
                                {canManage ? (
                                    <Button
                                        variant="outline"
                                        size="sm"
                                        onClick={() =>
                                            router.post(
                                                `/server/${server.uuid}/metrics/toggle`,
                                                {},
                                                { preserveScroll: true },
                                            )
                                        }
                                    >
                                        Disable metrics
                                    </Button>
                                ) : null}
                            </div>
                        }
                    >
                        <form
                            className="flex flex-col gap-4"
                            onSubmit={(event) => {
                                event.preventDefault();
                                saveSettings();
                            }}
                        >
                            <div className="grid gap-4 lg:grid-cols-3">
                                <div className="flex flex-col gap-2">
                                    <Label htmlFor="refreshRateSeconds">Collection rate</Label>
                                    <Input
                                        id="refreshRateSeconds"
                                        type="number"
                                        min={1}
                                        value={String(form.data.refreshRateSeconds)}
                                        disabled={!canManage}
                                        onChange={(event) =>
                                            form.setData('refreshRateSeconds', Number(event.target.value))
                                        }
                                    />
                                    {form.errors.refreshRateSeconds ? (
                                        <p className="text-error text-[11px]">{form.errors.refreshRateSeconds}</p>
                                    ) : null}
                                </div>
                                <div className="flex flex-col gap-2">
                                    <Label htmlFor="historyDays">History retention</Label>
                                    <Input
                                        id="historyDays"
                                        type="number"
                                        min={1}
                                        value={String(form.data.historyDays)}
                                        disabled={!canManage}
                                        onChange={(event) => form.setData('historyDays', Number(event.target.value))}
                                    />
                                    {form.errors.historyDays ? (
                                        <p className="text-error text-[11px]">{form.errors.historyDays}</p>
                                    ) : null}
                                </div>
                                <div className="flex flex-col gap-2">
                                    <Label htmlFor="pushIntervalSeconds">Push interval</Label>
                                    <Input
                                        id="pushIntervalSeconds"
                                        type="number"
                                        min={10}
                                        value={String(form.data.pushIntervalSeconds)}
                                        disabled={!canManage}
                                        onChange={(event) =>
                                            form.setData('pushIntervalSeconds', Number(event.target.value))
                                        }
                                    />
                                    {form.errors.pushIntervalSeconds ? (
                                        <p className="text-error text-[11px]">{form.errors.pushIntervalSeconds}</p>
                                    ) : null}
                                </div>
                            </div>
                            <div className="flex flex-wrap items-end gap-3">
                                <div className="flex max-w-xs flex-col gap-2">
                                    <Label>Time range</Label>
                                    <Select
                                        value={String(range)}
                                        onValueChange={(value) => {
                                            const next = Number(value);
                                            setRange(next);
                                            setIsLive(next <= 60);
                                        }}
                                    >
                                        <SelectTrigger>
                                            <SelectValue />
                                        </SelectTrigger>
                                        <SelectContent>
                                            {ranges.map((option) => (
                                                <SelectItem key={option.value} value={String(option.value)}>
                                                    {option.label}
                                                </SelectItem>
                                            ))}
                                        </SelectContent>
                                    </Select>
                                </div>
                                {canManage ? (
                                    <Button type="submit" disabled={form.processing}>
                                        Save
                                    </Button>
                                ) : null}
                                <Button type="button" variant="outline" onClick={() => void fetchSeries()}>
                                    {loading ? 'Loading…' : 'Refresh'}
                                </Button>
                            </div>
                            <p className="text-muted-foreground text-[11px]">
                                Ranges up to one hour refresh live every five seconds. Longer ranges load once; turn on
                                live refresh to update them every minute.
                            </p>
                        </form>
                    </SettingsSection>

                    <div className="grid gap-6 lg:grid-cols-2">
                        <div className="lg:col-span-2">
                            <Chart
                                title="CPU usage"
                                description="Average usage of all CPU cores on this server. 100% means that all cores are fully busy."
                                kind="percent"
                                lines={[{ name: 'CPU', color: '#3b82f6', points: series.cpuSeries }]}
                            />
                        </div>
                        <Chart
                            title="Memory usage"
                            description="Percentage of physical memory currently used by this server."
                            kind="percent"
                            lines={[{ name: 'Memory', color: '#8b5cf6', points: series.memorySeries }]}
                        />
                        <Chart
                            title="Network throughput"
                            description="Receive and transmit rate across the server's network interfaces."
                            kind="bytes"
                            lines={[
                                { name: 'RX', color: '#10b981', points: series.networkRxSeries },
                                { name: 'TX', color: '#f59e0b', points: series.networkTxSeries },
                            ]}
                        />
                        <Chart
                            title="Load average"
                            description="One minute load average reported by the server."
                            kind="number"
                            lines={[{ name: 'Load', color: '#14b8a6', points: series.loadSeries }]}
                        />
                        <Chart
                            title="Disk usage"
                            description="Percentage of the root filesystem used by this server."
                            kind="percent"
                            lines={[{ name: 'Disk', color: '#ef4444', points: series.diskSeries }]}
                        />
                    </div>
                </>
            )}
        </ServerShell>
    );
}
