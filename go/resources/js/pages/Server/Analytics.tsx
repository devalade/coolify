import { Link, router, useForm } from '@inertiajs/react';
import { useState } from 'react';
import { toast } from '@ui-sdk/react/toast';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U14ServerShell from '@/components/server/U14ServerShell';
import { Sparkline } from '@/components/u01/Sparkline';
import { Button } from '@/components/ui/button';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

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
    uniqueVisitors: number;
}

interface Bucket {
    bucket: number;
    s2xx: number;
    s3xx: number;
    s4xx: number;
    s5xx: number;
    requests: number;
    uniqueVisitors: number;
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

interface PathRow {
    path: string;
    domain: string | null;
    requests: number;
    s4xx: number;
    s5xx: number;
    p95: number;
}

interface AnalyticsData {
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
    topHosts: { host: string; requests: number; bandwidth: number }[];
    topPaths: PathRow[];
    attribution: string | null;
    ipMode: string;
    series: Bucket[];
    scoped: boolean;
}

interface Settings {
    enabled: boolean;
    unsupportedReason: string;
    trafficTopn: number;
    sampleThreshold: number;
    retention1hDays: number;
    retention1dDays: number;
    geoipEnabled: boolean;
    geoipRefreshDays: number;
    geoipLicenseKey: string;
    trafficIpMode: string;
    caddyRedeployNote: boolean;
    outdatedCaddyImage: string;
}

interface AnalyticsProps {
    shell: Shell;
    server: ServerSummary;
    canManage: boolean;
    settings: Settings;
    analytics: AnalyticsData;
}

export default function ServerAnalytics({ shell, server, canManage, settings, analytics }: AnalyticsProps) {
    const [confirmToggle, setConfirmToggle] = useState(false);
    const form = useForm({
        traffic_topn: settings.trafficTopn,
        sample_threshold: settings.sampleThreshold,
        retention_1h_days: settings.retention1hDays,
        retention_1d_days: settings.retention1dDays,
        geoip_enabled: settings.geoipEnabled ? '1' : '0',
        geoip_refresh_days: settings.geoipRefreshDays,
        geoip_license_key: settings.geoipLicenseKey,
        traffic_ip_mode: settings.trafficIpMode,
    });

    const save = () => {
        form.post(`/server/${server.uuid}/analytics/settings`, {
            preserveScroll: true,
            onSuccess: () => toast.success('Traffic analytics settings updated. Restarting Sentinel.'),
            onError: () => toast.error('The traffic analytics settings were not saved.'),
        });
    };

    const toggle = () => {
        router.post(
            `/server/${server.uuid}/analytics/toggle`,
            {},
            {
                preserveScroll: true,
                onSuccess: () => setConfirmToggle(false),
                onError: () => toast.error('Traffic analytics could not be toggled.'),
            },
        );
    };

    return (
        <U14ServerShell
            shell={shell}
            server={server}
            active="analytics"
            actions={
                <Link
                    href={`/analytics?server=${server.uuid}`}
                    className="bg-card hover:bg-accent rounded-lg border px-3 py-1.5 text-[12px] font-medium"
                >
                    Full analytics
                </Link>
            }
        >
            <SettingsSection
                title="Traffic analytics"
                description="Control proxy traffic collection, retention, and visitor geolocation for this server."
                actions={
                    settings.enabled && canManage ? (
                        <Button type="button" variant="outline" size="sm" onClick={() => setConfirmToggle(true)}>
                            Disable traffic analytics
                        </Button>
                    ) : null
                }
            >
                {settings.outdatedCaddyImage ? (
                    <p
                        role="note"
                        className="border-warning/30 bg-warning/5 mb-4 rounded-lg border px-3 py-2 text-[12px]"
                    >
                        The saved Caddy image ({settings.outdatedCaddyImage}) is older than the recommended image.
                        Update it before enabling traffic analytics.
                    </p>
                ) : null}

                {!settings.enabled ? (
                    <div className="flex min-h-28 flex-col items-center justify-center gap-2 rounded-lg border border-dashed px-6 text-center">
                        <p className="text-[13px] font-medium">Traffic analytics is disabled</p>
                        <p className="text-muted-foreground max-w-md text-[12px]">
                            {settings.unsupportedReason ||
                                'Enable traffic analytics to collect proxy access logs and geolocate visitor traffic.'}
                        </p>
                        {canManage && !settings.unsupportedReason ? (
                            <Button type="button" size="sm" onClick={() => setConfirmToggle(true)}>
                                Enable traffic analytics
                            </Button>
                        ) : null}
                    </div>
                ) : (
                    <>
                        {settings.caddyRedeployNote ? (
                            <p role="note" className="mb-4 rounded-lg border bg-sky-500/5 px-3 py-2 text-[12px]">
                                Caddy logs a resource only after you redeploy it.
                            </p>
                        ) : null}
                        <div className="grid gap-4 lg:grid-cols-2">
                            <NumberField
                                id="trafficTopn"
                                label="Top-N cap"
                                helper="Maximum distinct values kept per dimension (paths, countries, browsers). Overflow folds into Other."
                                value={form.data.traffic_topn}
                                error={form.errors.traffic_topn}
                                onChange={(value) => form.setData('traffic_topn', value)}
                                disabled={!canManage}
                                min={1}
                            />
                            <NumberField
                                id="trafficSampleThreshold"
                                label="Sample threshold"
                                helper="Events per second above which Sentinel starts sampling. 0 disables sampling."
                                value={form.data.sample_threshold}
                                error={form.errors.sample_threshold}
                                onChange={(value) => form.setData('sample_threshold', value)}
                                disabled={!canManage}
                                min={0}
                            />
                            <NumberField
                                id="trafficRetention1hDays"
                                label="Hourly retention"
                                helper="Days of hourly rollups to keep. This is the fine-grained history window."
                                value={form.data.retention_1h_days}
                                error={form.errors.retention_1h_days}
                                onChange={(value) => form.setData('retention_1h_days', value)}
                                disabled={!canManage}
                                min={1}
                            />
                            <NumberField
                                id="trafficRetention1dDays"
                                label="Daily retention"
                                helper="Days of daily rollups to keep before deletion."
                                value={form.data.retention_1d_days}
                                error={form.errors.retention_1d_days}
                                onChange={(value) => form.setData('retention_1d_days', value)}
                                disabled={!canManage}
                                min={1}
                            />
                            <div className="flex flex-col gap-1.5">
                                <Label htmlFor="isGeoipEnabled">Geolocation</Label>
                                <Select
                                    value={form.data.geoip_enabled}
                                    onValueChange={(value) => form.setData('geoip_enabled', value ?? '1')}
                                    disabled={!canManage}
                                >
                                    <SelectTrigger id="isGeoipEnabled" className="w-full">
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="1">Enabled</SelectItem>
                                        <SelectItem value="0">Disabled</SelectItem>
                                    </SelectContent>
                                </Select>
                                <p className="text-muted-foreground text-[11px]">
                                    Country enrichment from visitor IPs. Disable to skip GeoIP lookups.
                                </p>
                            </div>
                            <div className="flex flex-col gap-1.5">
                                <Label htmlFor="trafficIpMode">Client IP addresses</Label>
                                <Select
                                    value={form.data.traffic_ip_mode}
                                    onValueChange={(value) => form.setData('traffic_ip_mode', value ?? 'full')}
                                    disabled={!canManage}
                                >
                                    <SelectTrigger id="trafficIpMode" className="w-full">
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="full">Full</SelectItem>
                                        <SelectItem value="anonymized">Anonymized (/24 IPv4, /48 IPv6)</SelectItem>
                                        <SelectItem value="off">Disabled</SelectItem>
                                    </SelectContent>
                                </Select>
                                <p className="text-muted-foreground text-[11px]">
                                    How Sentinel stores visitor IPs for the Top IPs list. Anonymized keeps only the
                                    network. Disabled does not store IPs or visitor cities.
                                </p>
                            </div>
                            <NumberField
                                id="geoipRefreshDays"
                                label="GeoIP refresh interval"
                                helper="Days between GeoIP database update checks."
                                value={form.data.geoip_refresh_days}
                                error={form.errors.geoip_refresh_days}
                                onChange={(value) => form.setData('geoip_refresh_days', value)}
                                disabled={!canManage}
                                min={1}
                            />
                            <div className="flex flex-col gap-1.5">
                                <Label htmlFor="geoipLicenseKey">MaxMind GeoIP license key</Label>
                                <Input
                                    id="geoipLicenseKey"
                                    type="password"
                                    placeholder="Optional"
                                    value={form.data.geoip_license_key}
                                    onChange={(event) => form.setData('geoip_license_key', event.target.value)}
                                    disabled={!canManage}
                                />
                                <p className="text-muted-foreground text-[11px]">
                                    Used to download the GeoLite2 database for visitor geolocation. Leave empty to use
                                    the default database source.
                                </p>
                            </div>
                        </div>
                        {canManage ? (
                            <div className="mt-4">
                                <Button type="button" onClick={save} disabled={form.processing}>
                                    Save
                                </Button>
                            </div>
                        ) : null}
                    </>
                )}
            </SettingsSection>

            {analytics.overview ? (
                <>
                    <div className="grid grid-cols-2 gap-px overflow-hidden rounded-xl border bg-muted lg:grid-cols-4 xl:grid-cols-6">
                        <Kpi
                            label="Requests"
                            value={compact(analytics.overview.requests)}
                            spark={analytics.series.map((b) => b.requests)}
                            color="#3b82f6"
                        />
                        <Kpi
                            label={`Unique visitors${analytics.uniquesApproximate ? ' ~' : ''}`}
                            value={compact(analytics.overview.uniqueVisitors)}
                            spark={analytics.series.map((b) => b.uniqueVisitors)}
                            color="#10b981"
                        />
                        <Kpi
                            label="Bandwidth"
                            value={bytes(analytics.overview.bytesIn + analytics.overview.bytesOut)}
                            color="#a855f7"
                        />
                        <Kpi
                            label="Error rate"
                            value={`${errorRate(analytics.overview)}%`}
                            spark={analytics.series.map((b) => b.s4xx + b.s5xx)}
                            color="#ef4444"
                        />
                        <Kpi label="P50 latency" value={latency(analytics.overview.latencyP50)} color="#f59e0b" />
                        <Kpi
                            label="P95 latency"
                            value={latency(analytics.overview.latencyP95)}
                            helper={analytics.latencyApproximate ? 'summed across servers' : undefined}
                        />
                    </div>

                    <section aria-labelledby="server-analytics-status">
                        <h2 id="server-analytics-status" className="mb-2 text-[13px] font-semibold">
                            Requests over time
                        </h2>
                        <StatusChart series={analytics.series} />
                    </section>

                    <div className="grid gap-6 xl:grid-cols-2">
                        <section aria-labelledby="server-analytics-apps">
                            <h2 id="server-analytics-apps" className="mb-2 text-[13px] font-semibold">
                                Applications and services
                            </h2>
                            {analytics.topApps.length === 0 ? (
                                <EmptyState text="No application traffic recorded in this range." />
                            ) : (
                                <div className="bg-card overflow-hidden rounded-xl border">
                                    {analytics.topApps.map((row) => (
                                        <div
                                            key={row.uuid}
                                            className="flex items-center gap-3 border-b px-4 py-2 text-[12px] last:border-b-0"
                                        >
                                            <div className="min-w-0 flex-1">
                                                <span className="truncate font-medium">{row.name}</span>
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

                        <section aria-labelledby="server-analytics-paths">
                            <h2 id="server-analytics-paths" className="mb-2 text-[13px] font-semibold">
                                Top paths
                            </h2>
                            {analytics.topPaths.length === 0 ? (
                                <EmptyState text="No paths recorded in this range." />
                            ) : (
                                <div className="bg-card overflow-x-auto rounded-xl border">
                                    <table className="w-full text-[12px]">
                                        <thead className="bg-muted/50 text-muted-foreground text-[11px]">
                                            <tr>
                                                <th className="px-3 py-2 text-left font-medium">Path</th>
                                                <th className="px-3 py-2 text-right font-medium">Requests</th>
                                                <th className="px-3 py-2 text-right font-medium">Errors</th>
                                                <th className="px-3 py-2 text-right font-medium">P95</th>
                                            </tr>
                                        </thead>
                                        <tbody>
                                            {analytics.topPaths.slice(0, 10).map((row) => (
                                                <tr key={`${row.domain}-${row.path}`} className="border-t">
                                                    <td className="max-w-md truncate px-3 py-2 font-mono text-[11px]">
                                                        {row.path}
                                                    </td>
                                                    <td className="px-3 py-2 text-right tabular-nums">
                                                        {compact(row.requests)}
                                                    </td>
                                                    <td className="px-3 py-2 text-right tabular-nums">
                                                        {compact(row.s4xx + row.s5xx)}
                                                    </td>
                                                    <td className="px-3 py-2 text-right tabular-nums">
                                                        {latency(row.p95)}
                                                    </td>
                                                </tr>
                                            ))}
                                        </tbody>
                                    </table>
                                </div>
                            )}
                        </section>
                    </div>

                    {analytics.attribution ? (
                        <p className="text-muted-foreground text-[11px]">Geolocation: {analytics.attribution}</p>
                    ) : null}
                </>
            ) : (
                <div className="bg-card flex min-h-40 flex-col items-center justify-center gap-2 rounded-xl border border-dashed p-6 text-center">
                    <p className="text-[13px] font-medium">No traffic data yet</p>
                    <p className="text-muted-foreground max-w-md text-[12px]">
                        Enable traffic analytics on this server, then visit one of its applications.
                    </p>
                </div>
            )}

            <Dialog open={confirmToggle} onOpenChange={setConfirmToggle}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>
                            {settings.enabled ? 'Disable traffic analytics?' : 'Enable traffic analytics?'}
                        </DialogTitle>
                        <DialogDescription>
                            {settings.enabled
                                ? 'Disabling traffic analytics restarts Sentinel and the proxy. Your applications will experience a brief interruption.'
                                : 'Enabling traffic analytics restarts Sentinel and the proxy. Your applications will experience a brief interruption.'}
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button type="button" variant={settings.enabled ? 'destructive' : 'default'} onClick={toggle}>
                            {settings.enabled ? 'Disable traffic analytics' : 'Enable traffic analytics'}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </U14ServerShell>
    );
}

function NumberField({
    id,
    label,
    helper,
    value,
    error,
    onChange,
    disabled,
    min,
}: {
    id: string;
    label: string;
    helper: string;
    value: number;
    error?: string;
    onChange: (value: number) => void;
    disabled: boolean;
    min: number;
}) {
    return (
        <div className="flex flex-col gap-1.5">
            <Label htmlFor={id}>{label}</Label>
            <Input
                id={id}
                type="number"
                min={min}
                value={String(value)}
                onChange={(event) => onChange(Number(event.target.value))}
                disabled={disabled}
            />
            {error ? (
                <p className="text-destructive text-xs">{error}</p>
            ) : (
                <p className="text-muted-foreground text-[11px]">{helper}</p>
            )}
        </div>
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
        return <EmptyState text="No request timeline recorded in this range." />;
    }
    const max = Math.max(1, ...series.map((bucket) => bucket.requests));

    return (
        <div className="bg-card rounded-xl border p-4">
            <div className="flex h-40 items-end gap-px">
                {series.map((bucket) => {
                    const total = Math.max(1, bucket.requests);
                    const height = (total / max) * 100;
                    const parts = [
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
                            title={`${bucket.requests} requests`}
                        >
                            <div
                                className="flex w-full flex-col justify-end overflow-hidden rounded-t-sm"
                                style={{ height: `${height}%` }}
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
        </div>
    );
}

function EmptyState({ text }: { text: string }) {
    return (
        <div className="bg-card flex min-h-20 items-center justify-center rounded-xl border border-dashed p-4">
            <p className="text-muted-foreground text-[12px]">{text}</p>
        </div>
    );
}

function errorRate(overview: Overview): string {
    if (overview.requests === 0) {
        return '0.00';
    }

    return (((overview.s4xx + overview.s5xx) / overview.requests) * 100).toFixed(2);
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
