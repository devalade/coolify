import { Form } from '@inertiajs/react';
import { Archive, Database, HardDrive } from 'lucide-react';

import type { Shell } from '@/components/app-shell/types';
import ServiceShell, { ServiceEmpty, ServiceMetric, ServiceSection } from '@/components/service/ServiceShell';
import type {
    U08BackupTarget,
    U08DatabaseBackup,
    U08Environment,
    U08Project,
    U08Service,
    U08VolumeBackup,
} from '@/components/service/types';
import { Button } from '@/components/ui/button';
import { Label } from '@/components/ui/label';

interface BackupsProps {
    shell: Shell;
    project: U08Project;
    environment: U08Environment;
    service: U08Service;
    volumeBackups: U08VolumeBackup[];
    databaseBackups: U08DatabaseBackup[];
    targets: U08BackupTarget[];
    scheduleCount: number;
    enabledCount: number;
    executionCount: number;
}

export default function ServiceBackups({
    shell,
    project,
    environment,
    service,
    volumeBackups,
    databaseBackups,
    targets,
    scheduleCount,
    enabledCount,
    executionCount,
}: BackupsProps) {
    const base = `/project/${project.uuid}/environment/${environment.uuid}/service/${service.uuid}`;
    const scheduledTargets = targets.filter((target) => !target.scheduled);

    return (
        <ServiceShell shell={shell} project={project} environment={environment} service={service} active="backups">
            <ServiceSection
                title="Backups"
                description="Database, persistent volume, and directory backup schedules for this service."
            >
                <div className="grid gap-4 sm:grid-cols-3">
                    <ServiceMetric label="Schedules" value={scheduleCount} />
                    <ServiceMetric label="Enabled" value={enabledCount} />
                    <ServiceMetric label="Total executions" value={executionCount} />
                </div>
            </ServiceSection>

            {service.canUpdate && scheduledTargets.length > 0 ? (
                <ServiceSection
                    title="Add storage backup"
                    description="Schedule one volume or directory of this service."
                >
                    <Form
                        action={`${base}/backups`}
                        method="post"
                        className="flex flex-col gap-4 sm:flex-row sm:items-end"
                    >
                        {({ processing }) => (
                            <>
                                <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                                    <Label htmlFor="target">Target</Label>
                                    <select
                                        id="target"
                                        name="target"
                                        className="border-input h-9 w-full rounded-md border bg-transparent px-3 text-[13px]"
                                        required
                                    >
                                        {scheduledTargets.map((target) => (
                                            <option key={target.key} value={target.key}>
                                                {target.part} · {target.label}
                                            </option>
                                        ))}
                                    </select>
                                </div>
                                <div className="flex w-full flex-col gap-1.5 sm:w-48">
                                    <Label htmlFor="frequency">Frequency</Label>
                                    <select
                                        id="frequency"
                                        name="frequency"
                                        defaultValue="daily"
                                        className="border-input h-9 rounded-md border bg-transparent px-3 text-[13px]"
                                    >
                                        <option value="every_minute">Every minute</option>
                                        <option value="hourly">Hourly</option>
                                        <option value="daily">Daily</option>
                                        <option value="weekly">Weekly</option>
                                        <option value="monthly">Monthly</option>
                                        <option value="yearly">Yearly</option>
                                    </select>
                                </div>
                                <Button type="submit" disabled={processing}>
                                    Create schedule
                                </Button>
                            </>
                        )}
                    </Form>
                </ServiceSection>
            ) : null}

            <ServiceSection
                title="Storage backups"
                description="Volumes and directories of the compose containers."
                flush
            >
                {volumeBackups.length === 0 ? (
                    <ServiceEmpty
                        title="No storage backup"
                        description="Add a volume or directory schedule, or add a backup to a target above."
                    />
                ) : (
                    <BackupTable />
                )}
            </ServiceSection>

            <ServiceSection title="Database backups" description="Scheduled dumps of the database containers." flush>
                {databaseBackups.length === 0 ? (
                    <ServiceEmpty
                        title="No database backup"
                        description="Create a database backup from the container settings to protect its data."
                    />
                ) : (
                    <div className="overflow-x-auto">
                        <table className="w-full min-w-[52rem] border-collapse text-left">
                            <thead>
                                <tr className="text-muted-foreground border-b text-[11px] font-medium">
                                    <th className="px-4 py-2.5 font-medium">Database</th>
                                    <th className="px-4 py-2.5 font-medium">Schedule</th>
                                    <th className="px-4 py-2.5 font-medium">Last run</th>
                                    <th className="px-4 py-2.5 font-medium">Executions</th>
                                    <th className="px-4 py-2.5 text-right font-medium">Actions</th>
                                </tr>
                            </thead>
                            <tbody>
                                {databaseBackups.map((backup) => (
                                    <tr key={backup.uuid} className="border-b last:border-b-0">
                                        <td className="px-4 py-3">
                                            <span className="flex items-center gap-2 text-[13px] font-medium">
                                                <Database
                                                    aria-hidden="true"
                                                    className="text-muted-foreground size-3.5"
                                                />
                                                {backup.database}
                                            </span>
                                        </td>
                                        <td className="text-muted-foreground px-4 py-3 text-[12px]">
                                            {backup.frequency}
                                        </td>
                                        <td className="text-muted-foreground px-4 py-3 text-[12px]">
                                            {backup.lastRun ? `${backup.lastRun} · ${backup.lastStatus}` : 'Never'}
                                        </td>
                                        <td className="text-muted-foreground px-4 py-3 text-[12px]">
                                            {backup.executions}
                                        </td>
                                        <td className="px-4 py-3 text-right">
                                            <Form
                                                action={`${base}/backups/database-run`}
                                                method="post"
                                                className="inline-flex"
                                            >
                                                {({ processing }) => (
                                                    <>
                                                        <input type="hidden" name="backup" value={backup.uuid} />
                                                        <Button
                                                            type="submit"
                                                            variant="ghost"
                                                            size="sm"
                                                            disabled={
                                                                processing || !backup.running || !service.canUpdate
                                                            }
                                                        >
                                                            Run now
                                                        </Button>
                                                    </>
                                                )}
                                            </Form>
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </ServiceSection>
        </ServiceShell>
    );

    function BackupTable() {
        return (
            <div className="overflow-x-auto">
                <table className="w-full min-w-[58rem] border-collapse text-left">
                    <thead>
                        <tr className="text-muted-foreground border-b text-[11px] font-medium">
                            <th className="px-4 py-2.5 font-medium">Target</th>
                            <th className="px-4 py-2.5 font-medium">Schedule</th>
                            <th className="px-4 py-2.5 font-medium">Last run</th>
                            <th className="px-4 py-2.5 font-medium">Executions</th>
                            <th className="px-4 py-2.5 text-right font-medium">Actions</th>
                        </tr>
                    </thead>
                    <tbody>
                        {volumeBackups.map((backup) => (
                            <tr key={backup.uuid} className="border-b last:border-b-0">
                                <td className="px-4 py-3">
                                    <span className="flex items-center gap-2 text-[13px] font-medium">
                                        <HardDrive aria-hidden="true" className="text-muted-foreground size-3.5" />
                                        {backup.target}
                                    </span>
                                    <span className="text-muted-foreground text-[11px]">
                                        {backup.targetType} · {backup.part}
                                    </span>
                                </td>
                                <td className="text-muted-foreground px-4 py-3 text-[12px]">
                                    {backup.frequency}
                                    {!backup.enabled ? ' · disabled' : ''}
                                </td>
                                <td className="text-muted-foreground px-4 py-3 text-[12px]">
                                    {backup.lastRun ? `${backup.lastRun} · ${backup.lastStatus}` : 'Never'}
                                </td>
                                <td className="text-muted-foreground px-4 py-3 text-[12px]">{backup.executions}</td>
                                <td className="px-4 py-3">
                                    <div className="flex justify-end gap-1">
                                        <Form action={`${base}/backups/run`} method="post" className="inline-flex">
                                            {({ processing }) => (
                                                <>
                                                    <input type="hidden" name="backup" value={backup.uuid} />
                                                    <Button
                                                        type="submit"
                                                        variant="ghost"
                                                        size="sm"
                                                        disabled={processing || !service.canUpdate}
                                                    >
                                                        Run now
                                                    </Button>
                                                </>
                                            )}
                                        </Form>
                                        <Form action={`${base}/backups/toggle`} method="post" className="inline-flex">
                                            {({ processing }) => (
                                                <>
                                                    <input type="hidden" name="backup" value={backup.uuid} />
                                                    <input
                                                        type="hidden"
                                                        name="enable"
                                                        value={backup.enabled ? 'false' : 'true'}
                                                    />
                                                    <Button
                                                        type="submit"
                                                        variant="ghost"
                                                        size="sm"
                                                        disabled={processing || !service.canUpdate}
                                                    >
                                                        {backup.enabled ? 'Disable' : 'Enable'}
                                                    </Button>
                                                </>
                                            )}
                                        </Form>
                                        <Form action={`${base}/backups/delete`} method="post" className="inline-flex">
                                            {({ processing }) => (
                                                <>
                                                    <input type="hidden" name="backup" value={backup.uuid} />
                                                    <Button
                                                        type="submit"
                                                        variant="ghost"
                                                        size="sm"
                                                        disabled={processing || !service.canUpdate}
                                                    >
                                                        <Archive aria-hidden="true" className="size-3.5" />
                                                        Delete
                                                    </Button>
                                                </>
                                            )}
                                        </Form>
                                    </div>
                                </td>
                            </tr>
                        ))}
                    </tbody>
                </table>
            </div>
        );
    }
}
