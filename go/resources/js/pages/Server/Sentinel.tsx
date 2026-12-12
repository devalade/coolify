import { Link, router, useForm } from '@inertiajs/react';
import { RefreshCw } from 'lucide-react';
import { useEffect, useState } from 'react';
import { toast } from '@ui-sdk/react/toast';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection, StatusBadge } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U14ServerShell from '@/components/server/U14ServerShell';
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

interface SentinelProps {
    shell: Shell;
    server: ServerSummary;
    canManage: boolean;
    isFunctional: boolean;
    isSentinel: boolean;
    status: string;
    statusLabel: string;
    statusType: 'success' | 'warning' | 'error';
    updatedAt: string;
    pushProblem: string;
    isMetricsEnabled: boolean;
    sentinelToken: string;
    sentinelUrl: string;
    debugEnabled: boolean;
    isDev: boolean;
    pushUrlInsecure: boolean;
}

const customImageKey = (serverUuid: string) => `sentinel_custom_docker_image_${serverUuid}`;

function readCustomImage(serverUuid: string): string {
    try {
        return window.localStorage.getItem(customImageKey(serverUuid)) ?? '';
    } catch {
        return '';
    }
}

function storeCustomImage(serverUuid: string, image: string) {
    try {
        if (image === '') {
            window.localStorage.removeItem(customImageKey(serverUuid));
        } else {
            window.localStorage.setItem(customImageKey(serverUuid), image);
        }
    } catch {
        // The override is a development convenience; without storage it applies to this restart only.
    }
}

export default function ServerSentinel(props: SentinelProps) {
    const { shell, server, canManage, isFunctional, isSentinel } = props;
    const [status, setStatus] = useState({ key: props.status, label: props.statusLabel, type: props.statusType });
    const [pushProblem, setPushProblem] = useState(props.pushProblem);
    const [confirm, setConfirm] = useState<'restart' | 'token' | 'defaults' | null>(null);
    // The override of the development image lives in the browser, as in the Livewire page.
    const [customImage, setCustomImage] = useState('');

    useEffect(() => {
        if (props.isDev) {
            setCustomImage(readCustomImage(server.uuid));
        }
    }, [props.isDev, server.uuid]);

    const form = useForm({
        sentinel_url: props.sentinelUrl,
        sentinel_token: props.sentinelToken,
        is_metrics_enabled: props.isMetricsEnabled ? '1' : '0',
        debug_enabled: props.debugEnabled ? '1' : '0',
    });

    useEffect(() => {
        const poll = () => {
            void fetch(`/server/${server.uuid}/sentinel/status`, { headers: { Accept: 'application/json' } })
                .then(async (response) => {
                    if (!response.ok) {
                        return null;
                    }

                    return (await response.json()) as {
                        status?: string;
                        statusLabel?: string;
                        statusType?: 'success' | 'warning' | 'error';
                        pushProblem?: string;
                    };
                })
                .then((body) => {
                    if (body?.status) {
                        setStatus({
                            key: body.status,
                            label: body.statusLabel ?? body.status,
                            type: body.statusType ?? 'warning',
                        });
                        setPushProblem(body.pushProblem ?? '');
                    }
                })
                .catch(() => undefined);
        };
        const timer = window.setInterval(poll, 10_000);

        return () => window.clearInterval(timer);
    }, [server.uuid]);

    const post = (url: string, data: Record<string, string> = {}) => {
        router.post(`/server/${server.uuid}${url}`, data, {
            preserveScroll: true,
            onSuccess: () => setConfirm(null),
            onError: (errors) => toast.error(Object.values(errors)[0] ?? 'The action could not be completed.'),
        });
    };

    const restart = () => post('/sentinel/restart', props.isDev ? { custom_image: customImage.trim() } : {});

    const applyCustomImage = () => {
        const image = customImage.trim();
        storeCustomImage(server.uuid, image);
        restart();
    };

    const restoreDefaults = () => {
        storeCustomImage(server.uuid, '');
        setCustomImage('');
        post('/sentinel/defaults');
    };

    const save = () => {
        form.post(`/server/${server.uuid}/sentinel`, {
            preserveScroll: true,
            onSuccess: () => toast.success('Sentinel settings updated. Restarting Sentinel.'),
            onError: () => toast.error('The Sentinel settings were not saved.'),
        });
    };

    return (
        <U14ServerShell
            shell={shell}
            server={server}
            active="sentinel"
            activeSub="configuration"
            actions={
                isFunctional ? (
                    <div className="flex flex-wrap items-center gap-2">
                        <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            disabled={!canManage}
                            onClick={() => setConfirm('restart')}
                        >
                            <RefreshCw aria-hidden="true" className="size-3.5" />
                            {status.key === 'in_sync' ? 'Restart' : 'Sync'}
                        </Button>
                        <Link
                            href={`/server/${server.uuid}/sentinel/logs`}
                            className="bg-card hover:bg-accent rounded-lg border px-3 py-1.5 text-[12px] font-medium"
                        >
                            Logs
                        </Link>
                    </div>
                ) : null
            }
        >
            {!isFunctional ? (
                <SettingsSection
                    title="Sentinel"
                    description="Monitor server and container health while collecting metrics."
                >
                    <EmptyState
                        title="Server validation required"
                        description="Validate this server before enabling Sentinel."
                    />
                </SettingsSection>
            ) : (
                <>
                    <SettingsSection
                        title="Sentinel"
                        description="Monitor server and container health while collecting historical metrics."
                        actions={<StatusBadge status={status.label} type={status.type} />}
                    >
                        {status.key === 'out_of_sync' ? (
                            <div
                                role="note"
                                className="border-warning/30 bg-warning/5 rounded-lg border px-3 py-2 text-[12px]"
                            >
                                <p className="font-medium">Sentinel is out of sync</p>
                                <p className="text-muted-foreground mt-1">
                                    Sentinel has not reported within the expected interval. Check these items before
                                    syncing again:
                                </p>
                                {pushProblem ? (
                                    <p className="mt-2">
                                        <span className="font-medium">Last error:</span>{' '}
                                        <code className="break-all font-mono text-[11px]">{pushProblem}</code>
                                    </p>
                                ) : null}
                                <ul className="text-muted-foreground mt-2 list-disc space-y-1 pl-4">
                                    <li>
                                        Confirm that the <code className="font-mono">coolify-sentinel</code> container
                                        is running.
                                    </li>
                                    <li>
                                        <Link
                                            href={`/server/${server.uuid}/sentinel/logs`}
                                            className="text-foreground font-medium underline underline-offset-2"
                                        >
                                            Open Sentinel logs
                                        </Link>{' '}
                                        and review recent connection or push errors.
                                    </li>
                                    <li>Confirm that the Coolify URL and Sentinel token match this configuration.</li>
                                </ul>
                                {!server.isLocalhost ? (
                                    <p className="text-muted-foreground mt-2">
                                        The remote server needs outbound access to this Coolify URL. Sentinel reporting
                                        does not require an inbound listening port.
                                    </p>
                                ) : null}
                            </div>
                        ) : status.key === 'restarting' ? (
                            <p className="text-muted-foreground text-[12px]">Sentinel is restarting.</p>
                        ) : status.key === 'in_sync' ? (
                            <p className="text-muted-foreground text-[12px]">
                                Sentinel is connected and reporting server health to this Coolify instance.
                            </p>
                        ) : (
                            <p className="text-muted-foreground text-[12px]">
                                Sentinel started and is waiting for its first authenticated report.
                            </p>
                        )}
                    </SettingsSection>

                    {isSentinel ? (
                        <SettingsSection
                            title="Connection"
                            description="Configure how Sentinel authenticates with and reports to Coolify."
                            actions={
                                <div className="flex flex-wrap items-center gap-2">
                                    <Button
                                        type="button"
                                        variant="outline"
                                        size="sm"
                                        disabled={!canManage}
                                        onClick={() => setConfirm('defaults')}
                                    >
                                        Restore defaults
                                    </Button>
                                    <Button
                                        type="button"
                                        variant="outline"
                                        size="sm"
                                        disabled={!canManage}
                                        onClick={() => setConfirm('token')}
                                    >
                                        Regenerate token
                                    </Button>
                                </div>
                            }
                        >
                            {props.pushUrlInsecure ? (
                                <div
                                    role="note"
                                    className="border-warning/30 bg-warning/5 mb-4 rounded-lg border px-3 py-2 text-[12px]"
                                >
                                    <p className="font-medium">Sentinel reports over plain HTTP</p>
                                    <p className="text-muted-foreground mt-1">
                                        Sentinel sends its token with every report. Over HTTP, the token and the server
                                        data are not encrypted on the network. Set an HTTPS Coolify URL.
                                    </p>
                                </div>
                            ) : null}
                            <div className="grid gap-4 lg:grid-cols-2">
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="sentinelCustomUrl">Coolify URL</Label>
                                    <Input
                                        id="sentinelCustomUrl"
                                        value={form.data.sentinel_url}
                                        onChange={(event) => form.setData('sentinel_url', event.target.value)}
                                        disabled={!canManage}
                                    />
                                    {form.errors.sentinel_url ? (
                                        <p className="text-destructive text-xs">{form.errors.sentinel_url}</p>
                                    ) : (
                                        <p className="text-muted-foreground text-[11px]">
                                            Public URL used by Sentinel to reach this Coolify instance.
                                        </p>
                                    )}
                                </div>
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="sentinelToken">Sentinel token</Label>
                                    <Input
                                        id="sentinelToken"
                                        type="password"
                                        value={form.data.sentinel_token}
                                        onChange={(event) => form.setData('sentinel_token', event.target.value)}
                                        disabled={!canManage}
                                    />
                                    {form.errors.sentinel_token ? (
                                        <p className="text-destructive text-xs">{form.errors.sentinel_token}</p>
                                    ) : (
                                        <p className="text-muted-foreground text-[11px]">
                                            Authentication token used by Sentinel.
                                        </p>
                                    )}
                                </div>
                            </div>
                            <div className="mt-4 flex flex-col gap-1.5">
                                <Label htmlFor="isMetricsEnabled">Metrics</Label>
                                <Select
                                    value={form.data.is_metrics_enabled}
                                    onValueChange={(value) => form.setData('is_metrics_enabled', value ?? '1')}
                                    disabled={!canManage}
                                >
                                    <SelectTrigger id="isMetricsEnabled" className="w-full">
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="1">Collect metrics</SelectItem>
                                        <SelectItem value="0">Do not collect metrics</SelectItem>
                                    </SelectContent>
                                </Select>
                            </div>
                            {canManage ? (
                                <div className="mt-4">
                                    <Button type="button" onClick={save} disabled={form.processing}>
                                        Save
                                    </Button>
                                </div>
                            ) : null}
                        </SettingsSection>
                    ) : null}

                    {isSentinel && props.isDev ? (
                        <SettingsSection
                            title="Development overrides"
                            description="Local testing controls that are unavailable in production."
                        >
                            <div className="grid gap-4 lg:grid-cols-2">
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="isSentinelDebugEnabled">Debug logging</Label>
                                    <Select
                                        value={form.data.debug_enabled}
                                        onValueChange={(value) => form.setData('debug_enabled', value ?? '0')}
                                        disabled={!canManage}
                                    >
                                        <SelectTrigger id="isSentinelDebugEnabled" className="w-full">
                                            <SelectValue />
                                        </SelectTrigger>
                                        <SelectContent>
                                            <SelectItem value="0">Standard logging</SelectItem>
                                            <SelectItem value="1">Enable debug logging</SelectItem>
                                        </SelectContent>
                                    </Select>
                                </div>
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="sentinelCustomDockerImage">Custom Docker image</Label>
                                    <div className="flex items-start gap-2">
                                        <Input
                                            id="sentinelCustomDockerImage"
                                            className="min-w-0 flex-1"
                                            placeholder="sentinel:latest"
                                            value={customImage}
                                            onChange={(event) => setCustomImage(event.target.value)}
                                            disabled={!canManage}
                                        />
                                        <Button
                                            type="button"
                                            variant="outline"
                                            disabled={!canManage}
                                            onClick={applyCustomImage}
                                        >
                                            Apply and restart
                                        </Button>
                                    </div>
                                    <p className="text-muted-foreground text-[11px]">
                                        Leave empty to use the default Sentinel image.
                                    </p>
                                </div>
                            </div>
                        </SettingsSection>
                    ) : null}
                </>
            )}

            <Dialog open={confirm !== null} onOpenChange={(open) => (open ? undefined : setConfirm(null))}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>
                            {confirm === 'token'
                                ? 'Regenerate the Sentinel token?'
                                : confirm === 'defaults'
                                  ? 'Restore the default Sentinel configuration?'
                                  : 'Restart Sentinel?'}
                        </DialogTitle>
                        <DialogDescription>
                            {confirm === 'token'
                                ? 'Sentinel restarts with a new token. The old token stops working immediately.'
                                : confirm === 'defaults'
                                  ? 'The generated Coolify URL and the default collection settings are restored, and debug logging is cleared. The Sentinel token and the metrics setting are kept.'
                                  : 'Sentinel restarts and reports again. The server is monitored while it restarts.'}
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button
                            type="button"
                            onClick={() => {
                                if (confirm === 'token') {
                                    post('/sentinel/token');
                                } else if (confirm === 'defaults') {
                                    restoreDefaults();
                                } else {
                                    restart();
                                }
                            }}
                        >
                            {confirm === 'token'
                                ? 'Regenerate token'
                                : confirm === 'defaults'
                                  ? 'Restore defaults'
                                  : 'Restart Sentinel'}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </U14ServerShell>
    );
}

function EmptyState({ title, description }: { title: string; description: string }) {
    return (
        <div className="flex min-h-28 flex-col items-center justify-center gap-1 rounded-lg border border-dashed px-6 text-center">
            <p className="text-[13px] font-medium">{title}</p>
            <p className="text-muted-foreground max-w-md text-[12px]">{description}</p>
        </div>
    );
}
