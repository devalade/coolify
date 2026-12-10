import { useForm } from '@inertiajs/react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U15ServerShell from '@/components/server/U15ServerShell';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

interface AdvancedSettings {
    diskUsageCheckFrequency: string;
    diskUsageThreshold: number;
    diskUsageIntervalHours: number;
    concurrentBuilds: number;
    dynamicTimeout: number;
    deploymentQueueLimit: number;
    backupCompressionCpu: number;
}

interface AdvancedProps {
    shell: Shell;
    server: ServerSummary;
    settings: AdvancedSettings;
    canManage: boolean;
}

export default function ServerAdvanced({ shell, server, settings, canManage }: AdvancedProps) {
    const form = useForm({ ...settings });

    return (
        <U15ServerShell shell={shell} server={server} active="advanced">
            <form
                className="flex flex-col gap-6"
                onSubmit={(event) => {
                    event.preventDefault();
                    form.post(`/server/${server.uuid}/advanced`, { preserveScroll: true });
                }}
            >
                <SettingsSection
                    title="Disk usage"
                    description="Control when Coolify checks this server and when your team is notified."
                >
                    <div className="grid gap-4 lg:grid-cols-3">
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="diskUsageCheckFrequency">Check frequency</Label>
                            <Input
                                id="diskUsageCheckFrequency"
                                value={form.data.diskUsageCheckFrequency}
                                onChange={(event) => form.setData('diskUsageCheckFrequency', event.target.value)}
                                placeholder="0 23 * * *"
                                disabled={!canManage}
                            />
                            {form.errors.diskUsageCheckFrequency ? (
                                <p className="text-error text-[11px]">{form.errors.diskUsageCheckFrequency}</p>
                            ) : null}
                            <p className="text-muted-foreground text-[11px]">
                                Cron expression or preset such as hourly, daily, weekly, monthly, or yearly.
                            </p>
                        </div>
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="diskUsageThreshold">Notification threshold</Label>
                            <Input
                                id="diskUsageThreshold"
                                type="number"
                                min={1}
                                max={99}
                                value={String(form.data.diskUsageThreshold)}
                                onChange={(event) => form.setData('diskUsageThreshold', Number(event.target.value))}
                                disabled={!canManage}
                            />
                            {form.errors.diskUsageThreshold ? (
                                <p className="text-error text-[11px]">{form.errors.diskUsageThreshold}</p>
                            ) : null}
                            <p className="text-muted-foreground text-[11px]">
                                Notify the team when root filesystem usage exceeds this percentage.
                            </p>
                        </div>
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="diskUsageIntervalHours">Notification interval (hours)</Label>
                            <Input
                                id="diskUsageIntervalHours"
                                type="number"
                                min={1}
                                max={720}
                                value={String(form.data.diskUsageIntervalHours)}
                                onChange={(event) => form.setData('diskUsageIntervalHours', Number(event.target.value))}
                                disabled={!canManage}
                            />
                            {form.errors.diskUsageIntervalHours ? (
                                <p className="text-error text-[11px]">{form.errors.diskUsageIntervalHours}</p>
                            ) : null}
                        </div>
                    </div>
                </SettingsSection>

                <SettingsSection
                    title="Backups"
                    description="Limit how much CPU volume backup compression may use on this server."
                >
                    <div className="flex max-w-xs flex-col gap-2">
                        <Label>Backup compression CPU</Label>
                        <Select
                            value={String(form.data.backupCompressionCpu)}
                            onValueChange={(value) => form.setData('backupCompressionCpu', Number(value))}
                            disabled={!canManage}
                        >
                            <SelectTrigger>
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                                <SelectItem value="25">Low (25%)</SelectItem>
                                <SelectItem value="50">Balanced (50%)</SelectItem>
                                <SelectItem value="75">High (75%)</SelectItem>
                                <SelectItem value="100">Maximum (100%)</SelectItem>
                            </SelectContent>
                        </Select>
                    </div>
                </SettingsSection>

                <SettingsSection
                    title="Builds"
                    description="Set deployment concurrency, execution timeouts, and queue capacity."
                >
                    <div className="grid gap-4 lg:grid-cols-3">
                        {(
                            [
                                [
                                    'concurrentBuilds',
                                    'Concurrent builds',
                                    'Maximum deployments that can build at the same time.',
                                ],
                                ['dynamicTimeout', 'Deployment timeout', 'Maximum deployment duration in seconds.'],
                                [
                                    'deploymentQueueLimit',
                                    'Queue limit',
                                    'Maximum queued deployments before new requests are rejected.',
                                ],
                            ] as const
                        ).map(([key, label, hint]) => (
                            <div key={key} className="flex flex-col gap-2">
                                <Label htmlFor={key}>{label}</Label>
                                <Input
                                    id={key}
                                    type="number"
                                    min={1}
                                    value={String(form.data[key])}
                                    onChange={(event) => form.setData(key, Number(event.target.value))}
                                    disabled={!canManage}
                                />
                                {form.errors[key] ? <p className="text-error text-[11px]">{form.errors[key]}</p> : null}
                                <p className="text-muted-foreground text-[11px]">{hint}</p>
                            </div>
                        ))}
                    </div>
                </SettingsSection>

                {canManage ? (
                    <div>
                        <Button type="submit" disabled={form.processing}>
                            Save
                        </Button>
                    </div>
                ) : null}
            </form>
        </U15ServerShell>
    );
}
