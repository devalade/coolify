import { router, useForm } from '@inertiajs/react';
import { Activity, ChevronDown } from 'lucide-react';
import { useState } from 'react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U15ServerShell from '@/components/server/U15ServerShell';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

interface CleanupSettings {
    frequency: string;
    threshold: number;
    force: boolean;
    deleteVolumes: boolean;
    deleteNetworks: boolean;
    disableImageRetention: boolean;
}

interface Execution {
    id: number;
    status: string;
    message: string;
    cleanupLog: string;
    createdAt: string;
    finishedAt: string;
}

interface DockerCleanupProps {
    shell: Shell;
    server: ServerSummary;
    settings: CleanupSettings;
    executions: Execution[] | null;
    stale: boolean;
    lastExecution: string;
    schedulerHealthy: boolean;
    canManage: boolean;
}

function statusBadge(status: string) {
    switch (status) {
        case 'success':
            return <span className="text-success text-[11px] font-medium">Success</span>;
        case 'running':
            return <span className="text-warning text-[11px] font-medium">In progress</span>;
        case 'failed':
            return <span className="text-error text-[11px] font-medium">Failed</span>;
        default:
            return <span className="text-muted-foreground text-[11px] font-medium">{status}</span>;
    }
}

function logLines(execution: Execution): string[] {
    if (!execution.cleanupLog) {
        return execution.message ? execution.message.split('\n') : [];
    }
    try {
        const decoded = JSON.parse(execution.cleanupLog) as { command?: string; output?: string }[];
        return decoded.flatMap((result) => [`$ ${result.command ?? ''}`, result.output ?? '']);
    } catch {
        return execution.message ? execution.message.split('\n') : [];
    }
}

export default function ServerDockerCleanup({
    shell,
    server,
    settings,
    executions,
    stale,
    lastExecution,
    schedulerHealthy,
    canManage,
}: DockerCleanupProps) {
    const form = useForm({ ...settings });
    const [selected, setSelected] = useState<number | null>(null);
    const rows = executions ?? [];

    return (
        <U15ServerShell shell={shell} server={server} active="docker-cleanup">
            <SettingsSection
                title="Docker cleanup"
                description="Remove unused Docker data and keep disk usage under control."
                actions={
                    canManage ? (
                        <Button
                            size="sm"
                            onClick={() =>
                                router.post(`/server/${server.uuid}/docker-cleanup/run`, {}, { preserveScroll: true })
                            }
                        >
                            <Activity aria-hidden="true" className="size-3.5" /> Run cleanup
                        </Button>
                    ) : null
                }
            >
                {stale ? (
                    <p className="border-warning/30 bg-warning/5 mb-4 rounded-lg border px-3 py-2 text-[12px]">
                        Docker cleanup may be stalled. The last cleanup ran {lastExecution || 'at an unknown time'}.
                        {!schedulerHealthy ? ' The scheduled job manager also appears inactive.' : ''}
                    </p>
                ) : null}
                <form
                    className="flex flex-col gap-4"
                    onSubmit={(event) => {
                        event.preventDefault();
                        form.post(`/server/${server.uuid}/docker-cleanup/settings`, { preserveScroll: true });
                    }}
                >
                    <div className="grid gap-4 sm:grid-cols-2">
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="frequency">Cleanup frequency</Label>
                            <Input
                                id="frequency"
                                value={form.data.frequency}
                                onChange={(event) => form.setData('frequency', event.target.value)}
                                placeholder="*/10 * * * *"
                                disabled={!canManage}
                            />
                            {form.errors.frequency ? (
                                <p className="text-error text-[11px]">{form.errors.frequency}</p>
                            ) : null}
                        </div>
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="threshold">Disk usage threshold (%)</Label>
                            <Input
                                id="threshold"
                                type="number"
                                min={1}
                                max={99}
                                value={String(form.data.threshold)}
                                onChange={(event) => form.setData('threshold', Number(event.target.value))}
                                disabled={!canManage}
                            />
                            {form.errors.threshold ? (
                                <p className="text-error text-[11px]">{form.errors.threshold}</p>
                            ) : null}
                        </div>
                    </div>
                    <div className="flex flex-col gap-2">
                        {(
                            [
                                ['force', 'Run cleanup on every schedule, not only above the threshold'],
                                ['deleteVolumes', 'Delete unused volumes'],
                                ['deleteNetworks', 'Delete unused networks'],
                                ['disableImageRetention', 'Keep images that Coolify would otherwise remove'],
                            ] as const
                        ).map(([key, label]) => (
                            <label key={key} className="flex items-center gap-2 text-[13px]">
                                <Checkbox
                                    checked={form.data[key]}
                                    disabled={!canManage}
                                    onCheckedChange={(checked) => form.setData(key, checked === true)}
                                />
                                {label}
                            </label>
                        ))}
                    </div>
                    {canManage ? (
                        <div>
                            <Button type="submit" disabled={form.processing}>
                                Save
                            </Button>
                        </div>
                    ) : null}
                </form>
            </SettingsSection>

            <SettingsSection title="Recent executions" description="The last 20 cleanup runs of this server.">
                {rows.length === 0 ? (
                    <p className="text-muted-foreground text-[12px]">
                        No cleanup executions. Run a manual cleanup or wait for the next scheduled execution.
                    </p>
                ) : (
                    <div className="flex flex-col">
                        {rows.map((execution) => {
                            const open = selected === execution.id;

                            return (
                                <div key={execution.id} className="border-b last:border-b-0">
                                    <button
                                        type="button"
                                        className="flex w-full items-center gap-3 py-3 text-left"
                                        onClick={() => setSelected(open ? null : execution.id)}
                                        aria-expanded={open}
                                    >
                                        <span className="w-20 shrink-0">{statusBadge(execution.status)}</span>
                                        <span className="min-w-0 flex-1">
                                            <span className="block text-[13px] font-medium">{execution.createdAt}</span>
                                            <span className="text-muted-foreground block text-[11px]">
                                                {execution.finishedAt ? `Finished ${execution.finishedAt}` : 'Running'}
                                            </span>
                                        </span>
                                        <ChevronDown
                                            aria-hidden="true"
                                            className={`text-muted-foreground size-4 shrink-0 transition-transform ${open ? 'rotate-180' : ''}`}
                                        />
                                    </button>
                                    {open ? (
                                        <div className="bg-muted/30 -mx-4 mb-3 rounded-lg px-4 py-3">
                                            <pre className="max-h-80 overflow-auto font-mono text-[11px] leading-5 whitespace-pre-wrap">
                                                {logLines(execution).join('\n') ||
                                                    'No output was recorded for this execution.'}
                                            </pre>
                                        </div>
                                    ) : null}
                                </div>
                            );
                        })}
                    </div>
                )}
            </SettingsSection>
        </U15ServerShell>
    );
}
