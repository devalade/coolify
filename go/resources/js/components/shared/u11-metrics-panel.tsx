import { Link } from '@inertiajs/react';
import { useEffect, useState } from 'react';

import { U04Select } from '@/components/application/ApplicationShell';
import { cn } from '@/lib/utils';

import { getJSON } from './u11-http';
import type { U11MetricsPage, U11MetricsState } from './u11-types';

const rangeLabels: Record<number, string> = {
    5: 'Last 5 minutes',
    10: 'Last 10 minutes',
    30: 'Last 30 minutes',
    60: 'Last hour',
    720: 'Last 12 hours',
    10080: 'Last week',
    43200: 'Last 30 days',
};

/**
 * The CPU and memory charts of one container, ported from
 * App\Livewire\Project\Shared\Metrics. Ranges up to an hour refresh every five
 * seconds; longer ranges load once, and live refresh then runs every minute.
 */
export default function U11MetricsPanel({ metrics }: { metrics: U11MetricsPage }) {
    const [interval, setInterval_] = useState(metrics.interval);
    const [live, setLive] = useState(metrics.live);
    const [state, setState] = useState<U11MetricsState | null>(null);

    useEffect(() => {
        if (metrics.availability !== '') {
            return;
        }
        const controller = new AbortController();
        const load = () =>
            void getJSON<U11MetricsState>(`${metrics.base}/metrics/data?interval=${interval}`, controller.signal).then(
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
        const timer = window.setInterval(load, interval <= 60 ? 5000 : 60000);

        return () => {
            controller.abort();
            window.clearInterval(timer);
        };
    }, [metrics.base, metrics.availability, interval, live]);

    const unavailable =
        metrics.availability !== '' ? metrics.availability : state && state.state !== 'ok' ? state.state : '';
    if (unavailable !== '') {
        return <Unavailable reason={unavailable} serverUuid={metrics.serverUuid} error={state?.error} />;
    }

    return (
        <div className="flex flex-col gap-5">
            <section className="bg-card flex flex-col gap-3 rounded-xl border p-3 shadow-sm">
                <div className="flex flex-wrap items-end justify-between gap-3">
                    <div className="w-full sm:w-64">
                        <U04Select
                            name="interval"
                            label="Time range"
                            defaultValue={String(interval)}
                            options={metrics.intervals.map((value) => ({
                                value: String(value),
                                label: rangeLabels[value] ?? `${value} minutes`,
                            }))}
                            onChange={(value) => {
                                const next = Number(value);
                                setInterval_(next);
                                setLive(next <= 60);
                            }}
                        />
                    </div>
                    <label className="flex items-center gap-2 text-[12px]">
                        <input type="checkbox" checked={live} onChange={(event) => setLive(event.target.checked)} />
                        Live refresh
                    </label>
                </div>
                <p className="text-muted-foreground text-[11px] leading-4">
                    Ranges up to one hour refresh every five seconds. Longer ranges load once; turn on live refresh to
                    update them every minute.
                </p>
            </section>

            <ChartCard
                title="CPU usage"
                description="CPU usage of the container, as in docker stats. 100% means one core is fully busy, so a container that uses more than one core can go above 100%."
                points={state?.cpu ?? []}
                format={(value) => `${Number(value.toFixed(value < 10 ? 2 : 1))}%`}
                color="var(--color-chart-1, #3b82f6)"
            />
            <ChartCard
                title="Memory usage"
                description="Memory used by the container."
                points={state?.memory ?? []}
                format={(value) =>
                    value >= 1024 ? `${Number((value / 1024).toFixed(1))} GB` : `${Math.round(value)} MB`
                }
                color="var(--color-chart-2, #10b981)"
            />
        </div>
    );
}

function Unavailable({ reason, serverUuid, error }: { reason: string; serverUuid: string; error?: string }) {
    const copy: Record<string, { title: string; description: string }> = {
        compose: {
            title: 'Metrics unavailable',
            description: 'Container metrics are not currently available for Docker Compose applications.',
        },
        disabled: {
            title: 'Metrics are not enabled',
            description: 'Enable metrics for this server before collecting usage data.',
        },
        stopped: {
            title: 'Container is not running',
            description: 'Start the resource to begin collecting CPU and memory metrics.',
        },
        unavailable: {
            title: 'Metrics are not available right now',
            description: error ?? 'Sentinel did not answer. Check that Sentinel runs on the server.',
        },
    };
    const text = copy[reason] ?? copy.unavailable;

    return (
        <section className="bg-card flex flex-col items-start gap-2 rounded-xl border p-4 shadow-sm">
            <h2 className="text-[13px] font-semibold">{text.title}</h2>
            <p className="text-muted-foreground text-[12px] leading-5">{text.description}</p>
            {reason === 'disabled' && serverUuid !== '' ? (
                <Link href={`/server/${serverUuid}/metrics`} className="text-[12px] underline underline-offset-2">
                    Server metrics
                </Link>
            ) : null}
        </section>
    );
}

function ChartCard({
    title,
    description,
    points,
    format,
    color,
}: {
    title: string;
    description: string;
    points: [number, number][];
    format: (value: number) => string;
    color: string;
}) {
    const width = 640;
    const height = 180;
    const values = points.map((point) => point[1]);
    const maximum = values.length > 0 ? Math.max(1, ...values) * 1.2 : 1;
    const path = points
        .map((point, index) => {
            const x = points.length === 1 ? 0 : (index / (points.length - 1)) * width;
            const y = height - (point[1] / maximum) * height;

            return `${index === 0 ? 'M' : 'L'}${x.toFixed(1)},${y.toFixed(1)}`;
        })
        .join(' ');
    const last = points.at(-1);

    return (
        <section className="bg-card flex flex-col gap-2 rounded-xl border p-4 shadow-sm">
            <div className="flex flex-wrap items-start justify-between gap-2">
                <div className="min-w-0">
                    <h2 className="text-[13px] font-semibold">{title}</h2>
                    <p className="text-muted-foreground mt-0.5 text-[11px] leading-4">{description}</p>
                </div>
                {last ? <span className="text-[13px] font-semibold tabular-nums">{format(last[1])}</span> : null}
            </div>
            <svg
                role="img"
                aria-label={`${title} chart`}
                viewBox={`0 0 ${width} ${height}`}
                preserveAspectRatio="none"
                className={cn('h-44 w-full', points.length === 0 && 'opacity-30')}
            >
                <line
                    x1="0"
                    y1={height}
                    x2={width}
                    y2={height}
                    stroke="currentColor"
                    strokeOpacity="0.15"
                    vectorEffect="non-scaling-stroke"
                />
                {path ? (
                    <path d={path} fill="none" stroke={color} strokeWidth="2" vectorEffect="non-scaling-stroke" />
                ) : null}
            </svg>
            {points.length === 0 ? <p className="text-muted-foreground text-[11px]">No data yet.</p> : null}
        </section>
    );
}
