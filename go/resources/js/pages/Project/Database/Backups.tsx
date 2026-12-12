import { Form, Link } from '@inertiajs/react';
import { useState } from 'react';
import { ArrowLeft, Database, Play, Trash2 } from 'lucide-react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { Button, buttonVariants } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { cn } from '@/lib/utils';
import { BackupUpload } from '@/components/database/u27-backup-upload';
import { postJSON } from '@/components/shared/u11-http';

import { DatabaseNav, U06Card } from './parts';
import type { U06Database, U06Environment, U06Project } from './types';

interface U07Schedule {
    uuid: string;
    frequency: string;
    enabled: boolean;
    saveS3: boolean;
    disableLocal: boolean;
    dumpAll: boolean;
    databasesToBackup: string;
    timeout: number;
    missingDays: number;
    amountLocal: number;
    daysLocal: number;
    maxLocal: number;
    amountS3: number;
    daysS3: number;
    maxS3: number;
    s3StorageIds: number[];
    s3Names: string[];
    latestStatus: string;
    latestRun: string;
    executions: number;
    canRun: boolean;
}

interface U07Execution {
    id: number;
    uuid: string;
    schedule: string;
    databaseName: string;
    status: string;
    size: number;
    startedAt: string;
    finishedAt: string;
    message: string;
    filename: string;
    localDeleted: boolean;
    s3Names: string[];
    s3Tooltip: string;
    hasLiveS3: boolean;
    downloadable: boolean;
}

interface U07ExecutionPage {
    items: U07Execution[];
    total: number;
    perPage: number;
    page: number;
    lastPage: number;
    sort: string;
}

interface U07Storage {
    id: number;
    uuid: string;
    name: string;
    usable: boolean;
}

interface U07Import {
    supported: boolean;
    running: boolean;
    databaseType: string;
    sqliteFiles: string[];
    restoreCommand: string;
}

interface U07Stats {
    schedules: number;
    enabled: number;
    executions: number;
}

interface BackupsProps {
    shell: Shell;
    project: U06Project;
    environment: U06Environment;
    database: U06Database;
    stats: U07Stats;
    schedules: U07Schedule[];
    executions: U07ExecutionPage;
    selected: U07Schedule | null;
    storages: U07Storage[];
    import: U07Import;
    canUpdate: boolean;
    canManage: boolean;
    canDelete: boolean;
    status: string;
}

export default function DatabaseBackups({
    shell,
    project,
    environment,
    database,
    stats,
    schedules,
    executions,
    selected,
    storages,
    import: importView,
    canUpdate,
    canManage,
    canDelete,
}: BackupsProps) {
    const base = `/project/${project.uuid}/environment/${environment.uuid}/database/${database.uuid}`;
    const backups = `${base}/backups`;
    const environmentHref = `/project/${project.uuid}/environment/${environment.uuid}`;
    const running = database.status.startsWith('running');

    return (
        <AppShell
            shell={shell}
            title={`${database.name} backups`}
            breadcrumb={[
                { label: project.name, href: `/project/${project.uuid}` },
                { label: environment.name, href: environmentHref },
                { label: database.name, href: base },
                { label: 'Backups', href: backups },
            ]}
        >
            <div className="flex min-w-0 flex-col gap-5">
                <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0">
                        <Link
                            href={environmentHref}
                            className="text-muted-foreground hover:text-foreground inline-flex items-center gap-1.5 text-[12px]"
                        >
                            <ArrowLeft aria-hidden="true" className="size-3.5" />
                            {environment.name}
                        </Link>
                        <div className="mt-1 flex min-w-0 flex-wrap items-center gap-2">
                            <h1 className="truncate text-2xl leading-7 font-semibold tracking-tight">
                                {database.name}
                            </h1>
                            <span className="text-muted-foreground inline-flex items-center gap-1.5 text-[12px]">
                                <span
                                    aria-hidden="true"
                                    className={cn('size-1.5 rounded-full', statusDot(database.statusType))}
                                />
                                {database.status}
                            </span>
                            <span className="text-muted-foreground text-[11px]">
                                {database.typeLabel}
                                {database.serverName ? ` on ${database.serverName}` : ''}
                            </span>
                        </div>
                    </div>
                </div>

                <div className="grid min-w-0 gap-6 xl:grid-cols-[190px_minmax(0,1fr)]">
                    <DatabaseNav base={base} type={database.type} active="backups" />

                    <div className="flex min-w-0 flex-col gap-5">
                        <U06Card
                            title="Database backups"
                            description="Automate database backups and track the latest execution for each schedule."
                        >
                            <div className="grid gap-4 sm:grid-cols-3">
                                <Stat label="Schedules" value={stats.schedules} />
                                <Stat label="Enabled" value={stats.enabled} />
                                <Stat label="Total executions" value={stats.executions} />
                            </div>
                        </U06Card>

                        {canManage ? (
                            <U06Card
                                title="New schedule"
                                description="Create a backup schedule. You can change its retention and S3 destinations after it exists."
                            >
                                <Form
                                    action={backups}
                                    method="post"
                                    className="flex flex-col gap-3 sm:flex-row sm:items-end"
                                >
                                    {({ processing, errors }) => (
                                        <>
                                            <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                                                <Label htmlFor="frequency">Frequency</Label>
                                                <Input
                                                    id="frequency"
                                                    name="frequency"
                                                    placeholder="0 0 * * * or daily"
                                                    required
                                                />
                                                {errors.frequency ? (
                                                    <p className="text-destructive text-[11px]">{errors.frequency}</p>
                                                ) : null}
                                            </div>
                                            <Button type="submit" disabled={processing}>
                                                Add schedule
                                            </Button>
                                        </>
                                    )}
                                </Form>
                            </U06Card>
                        ) : null}

                        <U06Card title="Schedules" description="Backup schedules of this database.">
                            {schedules.length === 0 ? (
                                <p className="text-muted-foreground text-[12px]">
                                    No scheduled backups. Create a schedule to start protecting this database.
                                </p>
                            ) : (
                                <div className="overflow-x-auto">
                                    <table className="w-full min-w-[52rem] border-collapse text-left">
                                        <thead>
                                            <tr className="text-muted-foreground border-b text-[11px] font-medium">
                                                <th className="px-3 py-2 font-medium">Schedule</th>
                                                <th className="px-3 py-2 font-medium">Status</th>
                                                <th className="px-3 py-2 font-medium">S3</th>
                                                <th className="px-3 py-2 font-medium">Last run</th>
                                                <th className="px-3 py-2 font-medium">Executions</th>
                                                <th className="px-3 py-2 text-right font-medium">Actions</th>
                                            </tr>
                                        </thead>
                                        <tbody>
                                            {schedules.map((schedule) => (
                                                <tr key={schedule.uuid} className="border-b last:border-b-0">
                                                    <td className="px-3 py-2.5">
                                                        <Link
                                                            href={`${backups}?schedule=${schedule.uuid}`}
                                                            className="text-[13px] font-medium hover:underline"
                                                        >
                                                            {schedule.frequency}
                                                        </Link>
                                                    </td>
                                                    <td className="px-3 py-2.5 text-[12px]">
                                                        {scheduleStatus(schedule)}
                                                    </td>
                                                    <td className="text-muted-foreground px-3 py-2.5 text-[12px]">
                                                        {schedule.s3Names.join(', ') || '-'}
                                                    </td>
                                                    <td className="text-muted-foreground px-3 py-2.5 text-[12px]">
                                                        {schedule.latestRun ||
                                                            (schedule.latestStatus === 'running'
                                                                ? 'Running now'
                                                                : 'Never')}
                                                    </td>
                                                    <td className="text-muted-foreground px-3 py-2.5 text-[12px]">
                                                        {schedule.executions}
                                                    </td>
                                                    <td className="px-3 py-2.5">
                                                        <div className="flex items-center justify-end gap-1">
                                                            {canManage ? (
                                                                <Form
                                                                    action={`${backups}/run`}
                                                                    method="post"
                                                                    className="inline-flex"
                                                                >
                                                                    {({ processing }) => (
                                                                        <>
                                                                            <input
                                                                                type="hidden"
                                                                                name="backup"
                                                                                value={schedule.uuid}
                                                                            />
                                                                            <Button
                                                                                type="submit"
                                                                                variant="ghost"
                                                                                size="sm"
                                                                                disabled={processing || !running}
                                                                            >
                                                                                <Play
                                                                                    aria-hidden="true"
                                                                                    className="size-3.5"
                                                                                />
                                                                                Back up now
                                                                            </Button>
                                                                        </>
                                                                    )}
                                                                </Form>
                                                            ) : null}
                                                            {canManage ? (
                                                                <Form
                                                                    action={`${backups}/toggle`}
                                                                    method="post"
                                                                    className="inline-flex"
                                                                >
                                                                    {({ processing }) => (
                                                                        <>
                                                                            <input
                                                                                type="hidden"
                                                                                name="backup"
                                                                                value={schedule.uuid}
                                                                            />
                                                                            <Button
                                                                                type="submit"
                                                                                variant="ghost"
                                                                                size="sm"
                                                                                disabled={processing}
                                                                            >
                                                                                {schedule.enabled
                                                                                    ? 'Disable'
                                                                                    : 'Enable'}
                                                                            </Button>
                                                                        </>
                                                                    )}
                                                                </Form>
                                                            ) : null}
                                                            <Link
                                                                href={`${backups}?schedule=${schedule.uuid}`}
                                                                className={cn(
                                                                    buttonVariants({ variant: 'ghost', size: 'sm' }),
                                                                )}
                                                            >
                                                                Edit
                                                            </Link>
                                                        </div>
                                                    </td>
                                                </tr>
                                            ))}
                                        </tbody>
                                    </table>
                                </div>
                            )}
                        </U06Card>

                        {selected && canManage ? (
                            <ScheduleEditor
                                base={backups}
                                schedule={selected}
                                storages={storages}
                                canDelete={canDelete}
                            />
                        ) : null}

                        <U06Card
                            title="Executions"
                            description="Review backup runs across every schedule of this database."
                        >
                            <div className="flex flex-wrap items-center justify-end gap-2 px-3 py-2">
                                {canDelete && executions.items.length > 0 ? (
                                    <>
                                        <Form
                                            action={`${backups}/executions/cleanup`}
                                            method="post"
                                            className="inline-flex"
                                        >
                                            {({ processing }) => (
                                                <>
                                                    <input type="hidden" name="mode" value="failed" />
                                                    <Button
                                                        type="submit"
                                                        variant="outline"
                                                        size="sm"
                                                        disabled={processing}
                                                    >
                                                        Clean failed backups
                                                    </Button>
                                                </>
                                            )}
                                        </Form>
                                        <Form
                                            action={`${backups}/executions/cleanup`}
                                            method="post"
                                            className="inline-flex"
                                        >
                                            {({ processing }) => (
                                                <>
                                                    <input type="hidden" name="mode" value="deleted" />
                                                    <Button
                                                        type="submit"
                                                        variant="outline"
                                                        size="sm"
                                                        disabled={processing}
                                                    >
                                                        Clean deleted entries
                                                    </Button>
                                                </>
                                            )}
                                        </Form>
                                    </>
                                ) : null}
                            </div>
                            {executions.items.length === 0 ? (
                                <p className="text-muted-foreground px-3 py-3 text-[12px]">
                                    No backup executions. History appears here after a schedule runs.
                                </p>
                            ) : (
                                <div className="overflow-x-auto">
                                    <table className="w-full min-w-[56rem] border-collapse text-left">
                                        <thead>
                                            <tr className="text-muted-foreground border-b text-[11px] font-medium">
                                                <SortHeader
                                                    base={backups}
                                                    sort={executions.sort}
                                                    column="schedule"
                                                    label="Schedule"
                                                />
                                                <SortHeader
                                                    base={backups}
                                                    sort={executions.sort}
                                                    column="status"
                                                    label="Status"
                                                />
                                                <th className="px-3 py-2 font-medium">S3</th>
                                                <th className="px-3 py-2 font-medium">Started</th>
                                                <SortHeader
                                                    base={backups}
                                                    sort={executions.sort}
                                                    column="size"
                                                    label="Size"
                                                />
                                                <th className="px-3 py-2 text-right font-medium">Actions</th>
                                            </tr>
                                        </thead>
                                        <tbody>
                                            {executions.items.map((execution) => (
                                                <ExecutionRow
                                                    key={execution.uuid}
                                                    base={backups}
                                                    execution={execution}
                                                    canManage={canManage}
                                                    canDelete={canDelete}
                                                />
                                            ))}
                                        </tbody>
                                    </table>
                                    <Pagination base={backups} page={executions} />
                                </div>
                            )}
                        </U06Card>

                        <ImportCard
                            base={backups}
                            databaseUuid={database.uuid}
                            view={importView}
                            storages={storages.filter((storage) => storage.usable)}
                            canUpdate={canUpdate}
                            databaseLabel={database.typeLabel}
                        />
                    </div>
                </div>
            </div>
        </AppShell>
    );
}

function Stat({ label, value }: { label: string; value: number }) {
    return (
        <div>
            <p className="text-muted-foreground text-[11px] font-medium">{label}</p>
            <p className="mt-1 text-xl font-semibold tabular-nums">{value}</p>
        </div>
    );
}

function ScheduleEditor({
    base,
    schedule,
    storages,
    canDelete,
}: {
    base: string;
    schedule: U07Schedule;
    storages: U07Storage[];
    canDelete: boolean;
}) {
    return (
        <U06Card title="Edit backup schedule" description={`${schedule.frequency} schedule`}>
            <Form action={`${base}/update`} method="post" className="flex flex-col gap-5">
                {({ processing, errors }) => (
                    <>
                        <input type="hidden" name="backup" value={schedule.uuid} />
                        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                            <Field
                                id="backup_frequency"
                                name="frequency"
                                label="Frequency"
                                value={schedule.frequency}
                                required
                                error={errors.frequency}
                            />
                            <Field
                                name="timeout"
                                label="Timeout (seconds)"
                                value={String(schedule.timeout)}
                                type="number"
                                required
                                error={errors.timeout}
                            />
                            <Field
                                name="missing_backup_notification_days"
                                label="Missing backup alert after (days)"
                                value={String(schedule.missingDays)}
                                type="number"
                                error={errors.missing_backup_notification_days}
                            />
                            <Select
                                name="enabled"
                                label="Status"
                                value={schedule.enabled ? '1' : '0'}
                                options={[
                                    { value: '1', label: 'Enabled' },
                                    { value: '0', label: 'Disabled' },
                                ]}
                            />
                            <Select
                                name="dump_all"
                                label="Database selection"
                                value={schedule.dumpAll ? '1' : '0'}
                                options={[
                                    { value: '0', label: 'Specific databases' },
                                    { value: '1', label: 'All databases' },
                                ]}
                            />
                            <Field
                                name="databases_to_backup"
                                label="Databases to back up"
                                value={schedule.databasesToBackup}
                                error={errors.databases_to_backup}
                            />
                        </div>

                        <div className="border-t pt-4">
                            <h3 className="text-[12px] font-semibold">S3 storage</h3>
                            <p className="text-muted-foreground mt-0.5 text-[11px]">
                                Each backup is uploaded to every selected storage.
                            </p>
                            <div className="mt-3 grid gap-4 sm:grid-cols-2">
                                <StoragePicker storages={storages} selected={schedule.s3StorageIds} />
                                <Select
                                    name="save_s3"
                                    label="S3 backups"
                                    value={schedule.saveS3 ? '1' : '0'}
                                    options={[
                                        { value: '0', label: 'Keep backups on the server only' },
                                        { value: '1', label: 'Upload to S3' },
                                    ]}
                                />
                                <Select
                                    name="disable_local_backup"
                                    label="Local copy"
                                    value={schedule.disableLocal ? '1' : '0'}
                                    options={[
                                        { value: '0', label: 'Keep local backup' },
                                        { value: '1', label: 'Delete after S3 upload' },
                                    ]}
                                />
                            </div>
                        </div>

                        <div className="border-t pt-4">
                            <h3 className="text-[12px] font-semibold">Retention</h3>
                            <p className="text-muted-foreground mt-0.5 text-[11px]">
                                The first reached limit removes the oldest backup. Use 0 for unlimited retention.
                            </p>
                            <div className="mt-3 grid gap-4 sm:grid-cols-3">
                                <Field
                                    name="database_backup_retention_amount_locally"
                                    label="Local backups to keep"
                                    value={String(schedule.amountLocal)}
                                    type="number"
                                />
                                <Field
                                    name="database_backup_retention_days_locally"
                                    label="Local days to keep"
                                    value={String(schedule.daysLocal)}
                                    type="number"
                                />
                                <Field
                                    name="database_backup_retention_max_storage_locally"
                                    label="Local maximum storage (GB)"
                                    value={String(schedule.maxLocal)}
                                    type="number"
                                />
                                <Field
                                    name="database_backup_retention_amount_s3"
                                    label="S3 backups to keep"
                                    value={String(schedule.amountS3)}
                                    type="number"
                                />
                                <Field
                                    name="database_backup_retention_days_s3"
                                    label="S3 days to keep"
                                    value={String(schedule.daysS3)}
                                    type="number"
                                />
                                <Field
                                    name="database_backup_retention_max_storage_s3"
                                    label="S3 maximum storage (GB)"
                                    value={String(schedule.maxS3)}
                                    type="number"
                                />
                            </div>
                        </div>

                        <div className="flex items-center justify-end gap-2">
                            <Button type="submit" disabled={processing}>
                                {processing ? 'Saving…' : 'Save changes'}
                            </Button>
                        </div>
                    </>
                )}
            </Form>

            {canDelete ? (
                <div className="border-destructive/30 mt-2 flex flex-col gap-3 rounded-lg border p-3">
                    <div>
                        <h3 className="text-[12px] font-semibold">Delete backup schedule</h3>
                        <p className="text-muted-foreground mt-0.5 text-[11px]">
                            This action cannot be undone. Choose which backup archives to remove.
                        </p>
                    </div>
                    <Form action={`${base}/delete`} method="post" className="flex flex-col gap-3">
                        {({ processing, errors }) => (
                            <>
                                <input type="hidden" name="backup" value={schedule.uuid} />
                                <div className="flex flex-wrap gap-4 text-[12px]">
                                    <label className="flex items-center gap-2">
                                        <input type="checkbox" name="delete_associated_backups_locally" value="1" />
                                        Delete local backups
                                    </label>
                                    <label className="flex items-center gap-2">
                                        <input type="checkbox" name="delete_associated_backups_s3" value="1" />
                                        Delete S3 copies
                                    </label>
                                </div>
                                <div className="flex flex-col gap-1.5 sm:max-w-sm">
                                    <Label htmlFor="delete-password">Current password</Label>
                                    <Input
                                        id="delete-password"
                                        name="password"
                                        type="password"
                                        autoComplete="current-password"
                                    />
                                    {errors.password ? (
                                        <p className="text-destructive text-[11px]">{errors.password}</p>
                                    ) : null}
                                </div>
                                <Button type="submit" variant="destructive" disabled={processing}>
                                    <Trash2 aria-hidden="true" className="size-3.5" />
                                    Delete schedule
                                </Button>
                            </>
                        )}
                    </Form>
                </div>
            ) : null}
        </U06Card>
    );
}

function StoragePicker({ storages, selected }: { storages: U07Storage[]; selected: number[] }) {
    const [ids, setIds] = useState<string[]>(selected.map(String));

    return (
        <div className="flex flex-col gap-1.5">
            <Label htmlFor="s3_storage_ids">S3 storages</Label>
            <input type="hidden" name="s3_storage_ids_csv" value={ids.join(',')} readOnly />
            <div
                id="s3_storage_ids"
                className="border-input bg-control flex min-h-24 flex-col gap-1 rounded-lg border px-2.5 py-2 text-[13px]"
            >
                {storages.length === 0 ? <span className="text-muted-foreground">No validated S3 storage</span> : null}
                {storages.map((storage) => (
                    <label key={storage.id} className="flex items-center gap-2">
                        <input
                            type="checkbox"
                            value={storage.id}
                            checked={ids.includes(String(storage.id))}
                            onChange={(event) =>
                                setIds((current) =>
                                    event.target.checked
                                        ? [...current, String(storage.id)]
                                        : current.filter((id) => id !== String(storage.id)),
                                )
                            }
                        />
                        {storage.name}
                        {storage.usable ? '' : ' (unavailable)'}
                    </label>
                ))}
            </div>
        </div>
    );
}

function ExecutionRow({
    base,
    execution,
    canManage,
    canDelete,
}: {
    base: string;
    execution: U07Execution;
    canManage: boolean;
    canDelete: boolean;
}) {
    return (
        <tr className="border-b align-top last:border-b-0">
            <td className="px-3 py-2.5 text-[12px] font-medium">{execution.schedule}</td>
            <td className="px-3 py-2.5 text-[12px]">
                <span className={statusClass(execution.status)}>{execution.status}</span>
                {execution.message ? (
                    <details className="mt-1">
                        <summary className="text-muted-foreground cursor-pointer text-[11px]">Output</summary>
                        <pre className="bg-muted mt-1 max-h-48 overflow-auto rounded-md p-2 font-mono text-[11px] whitespace-pre-wrap">
                            {execution.message}
                        </pre>
                    </details>
                ) : null}
            </td>
            <td className="text-muted-foreground px-3 py-2.5 text-[12px]" title={execution.s3Tooltip}>
                {execution.s3Names.join(', ') || '-'}
            </td>
            <td className="text-muted-foreground px-3 py-2.5 text-[12px]">
                {execution.startedAt || '-'}
                {execution.finishedAt ? <span className="block text-[11px]">Ended {execution.finishedAt}</span> : null}
            </td>
            <td className="text-muted-foreground px-3 py-2.5 text-[12px]">
                {execution.size > 0 ? formatBytes(execution.size) : '-'}
            </td>
            <td className="px-3 py-2.5">
                <div className="flex items-center justify-end gap-1">
                    {canManage && execution.downloadable ? (
                        <a
                            href={`/download/backup/${execution.id}`}
                            className={cn(buttonVariants({ variant: 'ghost', size: 'sm' }))}
                        >
                            Download
                        </a>
                    ) : null}
                    {canDelete ? (
                        <details className="relative">
                            <summary className="text-destructive inline-flex cursor-pointer items-center gap-1 rounded-md px-2 py-1 text-[12px] font-medium">
                                <Trash2 aria-hidden="true" className="size-3.5" />
                                Delete
                            </summary>
                            <Form
                                action={`${base}/executions/delete`}
                                method="post"
                                className="mt-2 flex w-64 flex-col gap-2 rounded-lg border p-3"
                            >
                                {({ processing, errors }) => (
                                    <>
                                        <input type="hidden" name="execution" value={execution.uuid} />
                                        {execution.hasLiveS3 ? (
                                            <label className="flex items-start gap-2 text-[11px]">
                                                <input
                                                    type="checkbox"
                                                    name="delete_backup_s3"
                                                    value="1"
                                                    className="mt-0.5"
                                                />
                                                Delete the backup from every S3 storage
                                            </label>
                                        ) : null}
                                        <Label htmlFor={`password-${execution.uuid}`} className="text-[11px]">
                                            Current password
                                        </Label>
                                        <Input
                                            id={`password-${execution.uuid}`}
                                            name="password"
                                            type="password"
                                            autoComplete="current-password"
                                        />
                                        {errors.password ? (
                                            <p className="text-destructive text-[11px]">{errors.password}</p>
                                        ) : null}
                                        <Button type="submit" variant="destructive" size="sm" disabled={processing}>
                                            Delete backup
                                        </Button>
                                    </>
                                )}
                            </Form>
                        </details>
                    ) : null}
                </div>
            </td>
        </tr>
    );
}

function ImportCard({
    base,
    databaseUuid,
    view,
    storages,
    canUpdate,
    databaseLabel,
}: {
    base: string;
    databaseUuid: string;
    view: U07Import;
    storages: U07Storage[];
    canUpdate: boolean;
    databaseLabel: string;
}) {
    const [source, setSource] = useState('server');
    const [uploaded, setUploaded] = useState(false);
    const [storageUuid, setStorageUuid] = useState(storages[0]?.uuid ?? '');
    const [s3Path, setS3Path] = useState('');
    const [checking, setChecking] = useState(false);
    const [fileSize, setFileSize] = useState<number | null>(null);
    const [checkError, setCheckError] = useState('');
    const [sqliteFile, setSqliteFile] = useState(view.sqliteFiles[0] ?? '');

    const resetCheck = () => {
        setFileSize(null);
        setCheckError('');
    };
    const checkFile = async () => {
        setChecking(true);
        resetCheck();
        const result = await postJSON<{ size?: number; sqliteDatabase?: string; message?: string }>(
            `${base}/import/check`,
            { s3_storage_uuid: storageUuid, path: s3Path },
        );
        setChecking(false);
        if (result.ok && typeof result.data?.size === 'number') {
            setFileSize(result.data.size);
            if (result.data.sqliteDatabase) {
                setSqliteFile(result.data.sqliteDatabase);
            }

            return;
        }
        setCheckError(result.data?.message ?? 'The storage could not be checked.');
    };

    return (
        <U06Card title="Import backup" description={`Restore a ${databaseLabel} backup into this database.`}>
            {!view.supported ? (
                <p className="text-muted-foreground text-[12px]">Restore is not supported for this database type.</p>
            ) : !view.running ? (
                <p className="text-muted-foreground text-[12px]">
                    The database must be running before Coolify can restore a backup.
                </p>
            ) : !canUpdate ? (
                <p className="text-muted-foreground text-[12px]">
                    You need write access on this database to restore a backup.
                </p>
            ) : (
                <Form
                    action={`${base}/import`}
                    method="post"
                    onSuccess={() => {
                        setUploaded(false);
                        setSource('server');
                        resetCheck();
                    }}
                    className="flex flex-col gap-4"
                >
                    {({ processing, errors }) => (
                        <>
                            <div className="grid gap-4 sm:grid-cols-2">
                                <Select
                                    name="source"
                                    label="Backup source"
                                    value={source}
                                    onChange={setSource}
                                    options={[
                                        { value: 'server', label: 'File on the server' },
                                        { value: 'upload', label: 'Upload a file', disabled: !uploaded },
                                        ...(storages.length > 0 ? [{ value: 's3', label: 'Backup storage' }] : []),
                                    ]}
                                />
                                {source === 's3' ? (
                                    <>
                                        <Select
                                            name="s3_storage_uuid"
                                            label="Storage"
                                            value={storageUuid}
                                            onChange={(value) => {
                                                setStorageUuid(value);
                                                resetCheck();
                                            }}
                                            options={storages.map((storage) => ({
                                                value: storage.uuid,
                                                label: storage.name,
                                            }))}
                                        />
                                        <div className="flex flex-col gap-1.5 sm:col-span-2">
                                            <Label htmlFor="s3-path">File path in the storage</Label>
                                            <div className="flex items-center gap-2">
                                                <Input
                                                    id="s3-path"
                                                    name="path"
                                                    value={s3Path}
                                                    onChange={(event) => {
                                                        setS3Path(event.target.value);
                                                        resetCheck();
                                                    }}
                                                    placeholder="/data/coolify/backups/databases/..."
                                                />
                                                <Button
                                                    type="button"
                                                    variant="outline"
                                                    disabled={checking || s3Path.trim() === ''}
                                                    onClick={() => void checkFile()}
                                                >
                                                    {checking ? 'Checking...' : 'Check file'}
                                                </Button>
                                            </div>
                                            {fileSize !== null ? (
                                                <p className="text-[11px] text-emerald-600">
                                                    File found in the storage. Size: {formatBytes(fileSize)}
                                                </p>
                                            ) : null}
                                            {checkError ? (
                                                <p className="text-destructive text-[11px]">{checkError}</p>
                                            ) : null}
                                        </div>
                                    </>
                                ) : (
                                    <Field
                                        name="path"
                                        label="File path on the server"
                                        value=""
                                        placeholder="/data/coolify/backups/databases/..."
                                    />
                                )}
                                <BackupUpload
                                    url={`/upload/backup/${databaseUuid}`}
                                    onReset={() => {
                                        setUploaded(false);
                                        setSource('server');
                                    }}
                                    onUploaded={() => {
                                        setUploaded(true);
                                        setSource('upload');
                                    }}
                                />
                                <Select
                                    name="dump_all"
                                    label="Backup contents"
                                    value="0"
                                    options={[
                                        { value: '0', label: 'Backup contains one database' },
                                        { value: '1', label: 'Backup contains all databases' },
                                    ]}
                                />
                                {view.databaseType !== 'standalone-sqlite' ? (
                                    <>
                                        <Checkbox name="replace_existing" label="Replace objects that already exist" />
                                        <Checkbox name="keep_owners" label="Keep owners and privileges" />
                                    </>
                                ) : null}
                                {view.sqliteFiles.length > 0 ? (
                                    <Select
                                        name="sqlite_database"
                                        label="Restore into"
                                        value={sqliteFile}
                                        onChange={setSqliteFile}
                                        options={view.sqliteFiles.map((file) => ({ value: file, label: file }))}
                                    />
                                ) : null}
                                <Checkbox name="restore_mysql_users" label="Restore users and privileges" />
                            </div>

                            <div className="flex flex-col gap-1.5">
                                <Label htmlFor="restore-command">Import command</Label>
                                <textarea
                                    id="restore-command"
                                    readOnly
                                    rows={8}
                                    value={view.restoreCommand}
                                    className="border-input bg-muted w-full rounded-lg border px-3 py-2 font-mono text-[11px] leading-5"
                                />
                            </div>

                            <div className="flex flex-col gap-1.5 sm:max-w-sm">
                                <Label htmlFor="import-password">Current password</Label>
                                <Input
                                    id="import-password"
                                    name="password"
                                    type="password"
                                    autoComplete="current-password"
                                />
                                {errors.password ? (
                                    <p className="text-destructive text-[11px]">{errors.password}</p>
                                ) : null}
                            </div>
                            {errors.import ? <p className="text-destructive text-[11px]">{errors.import}</p> : null}
                            {errors.path ? <p className="text-destructive text-[11px]">{errors.path}</p> : null}
                            {errors.source ? <p className="text-destructive text-[11px]">{errors.source}</p> : null}

                            <div className="flex items-center justify-end">
                                <Button type="submit" disabled={processing || (source === 's3' && fileSize === null)}>
                                    <Database aria-hidden="true" className="size-3.5" />
                                    Restore backup
                                </Button>
                            </div>
                        </>
                    )}
                </Form>
            )}
        </U06Card>
    );
}

function Field({
    id,
    name,
    label,
    value,
    type = 'text',
    placeholder,
    required,
    error,
}: {
    id?: string;
    name: string;
    label: string;
    value: string;
    type?: string;
    placeholder?: string;
    required?: boolean;
    error?: string;
}) {
    const fieldId = id ?? name;

    return (
        <div className="flex flex-col gap-1.5">
            <Label htmlFor={fieldId}>{label}</Label>
            <Input
                id={fieldId}
                name={name}
                type={type}
                defaultValue={value}
                placeholder={placeholder}
                required={required}
            />
            {error ? <p className="text-destructive text-[11px]">{error}</p> : null}
        </div>
    );
}

function Select({
    name,
    label,
    value,
    options,
    onChange,
}: {
    name: string;
    label: string;
    value: string;
    options: { value: string; label: string; disabled?: boolean }[];
    /** Makes the select controlled by the caller. */
    onChange?: (value: string) => void;
}) {
    return (
        <div className="flex flex-col gap-1.5">
            <Label htmlFor={name}>{label}</Label>
            <select
                id={name}
                name={name}
                {...(onChange ? { value, onChange: (event) => onChange(event.target.value) } : { defaultValue: value })}
                className="border-input bg-control h-8 rounded-lg border px-2.5 text-[13px] outline-none focus-visible:ring-2"
            >
                {options.map((option) => (
                    <option key={option.value} value={option.value} disabled={option.disabled}>
                        {option.label}
                    </option>
                ))}
            </select>
        </div>
    );
}

function Checkbox({ name, label }: { name: string; label: string }) {
    return (
        <label className="flex items-center gap-2 text-[12px]">
            <input type="checkbox" name={name} value="1" />
            {label}
        </label>
    );
}

function SortHeader({ base, sort, column, label }: { base: string; sort: string; column: string; label: string }) {
    const descending = sort === `${column}_desc`;
    const next = descending ? `${column}_asc` : `${column}_desc`;

    return (
        <th className="px-3 py-2 font-medium">
            <Link href={`${base}?sort=${next}`} className="hover:text-foreground">
                {label}
                {sort.startsWith(column) ? (descending ? ' ↓' : ' ↑') : ''}
            </Link>
        </th>
    );
}

function Pagination({ base, page }: { base: string; page: U07ExecutionPage }) {
    if (page.lastPage <= 1) {
        return null;
    }

    return (
        <div className="text-muted-foreground flex items-center justify-between border-t px-3 py-2 text-[11px]">
            <span>
                Page {page.page} of {page.lastPage} · {page.total} executions
            </span>
            <div className="flex items-center gap-2">
                {page.page > 1 ? (
                    <Link href={`${base}?page=${page.page - 1}`} className="hover:text-foreground">
                        Previous
                    </Link>
                ) : null}
                {page.page < page.lastPage ? (
                    <Link href={`${base}?page=${page.page + 1}`} className="hover:text-foreground">
                        Next
                    </Link>
                ) : null}
            </div>
        </div>
    );
}

function scheduleStatus(schedule: U07Schedule): string {
    if (schedule.latestStatus === 'running') {
        return 'In progress';
    }
    if (schedule.latestStatus === 'success') {
        return 'Success';
    }
    if (schedule.latestStatus === 'failed') {
        return 'Failed';
    }

    return schedule.enabled ? 'Waiting' : 'Disabled';
}

function statusClass(status: string): string {
    if (status === 'success') {
        return 'text-emerald-600';
    }
    if (status === 'failed') {
        return 'text-destructive';
    }
    if (status === 'running') {
        return 'text-warning';
    }

    return '';
}

function statusDot(type: string): string {
    if (type === 'success') {
        return 'bg-emerald-500';
    }
    if (type === 'warning') {
        return 'bg-warning';
    }
    if (type === 'error') {
        return 'bg-destructive';
    }

    return 'bg-muted-foreground';
}

function formatBytes(size: number): string {
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    let value = size;
    let unit = 0;
    while (value >= 1024 && unit < units.length - 1) {
        value /= 1024;
        unit++;
    }

    return unit === 0 ? `${size} B` : `${value.toFixed(1)} ${units[unit]}`;
}
