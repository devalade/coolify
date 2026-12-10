import { router, useForm } from '@inertiajs/react';
import type { FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { BoolField, CheckField, Section, TextField } from '@/components/settings/fields';
import SettingsTabs from '@/components/settings/SettingsTabs';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';

interface Schedule {
    uuid: string;
    frequency: string;
    enabled: boolean;
    saveS3: boolean;
    disableLocal: boolean;
    dumpAll: boolean;
    databasesToBackup: string;
    timeout: string;
    missingDays: string;
    amountLocal: string;
    daysLocal: string;
    maxLocal: string;
    amountS3: string;
    daysS3: string;
    maxS3: string;
    s3StorageIds: number[];
}

interface Execution {
    id: number;
    status: string;
    size: number;
    startedAt: string;
    finishedAt: string;
    message: string;
    filename: string;
    downloadable: boolean;
}

interface Props {
    shell: Shell;
    server: { uuid: string; functional: boolean };
    database: { name: string; description: string; uuid: string; postgresUser: string } | null;
    schedule: Schedule | null;
    storages: { id: number; name: string; usable: boolean }[];
    executions: Execution[];
    isBackupBeforeUpdateEnabled: boolean;
}

function formatSize(bytes: number): string {
    if (bytes <= 0) {
        return '0 B';
    }
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    const index = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);

    return `${(bytes / 1024 ** index).toFixed(index === 0 ? 0 : 1)} ${units[index]}`;
}

function ScheduleForm({ schedule, storages }: { schedule: Schedule; storages: Props['storages'] }) {
    const form = useForm<Omit<Schedule, 'uuid'>>({ ...schedule });
    const data = form.data;

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.patch('/settings/backup/schedule', { preserveScroll: true });
    };
    const toggleStorage = (id: number, on: boolean) =>
        form.setData(
            's3StorageIds',
            on ? [...data.s3StorageIds, id] : data.s3StorageIds.filter((value) => value !== id),
        );

    return (
        <form onSubmit={submit}>
            <Section
                title="Schedule"
                actions={
                    <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        onClick={() => router.post('/settings/backup/run', {})}
                    >
                        Backup now
                    </Button>
                }
                footer={
                    <Button type="submit" size="sm" disabled={form.processing}>
                        Save
                    </Button>
                }
            >
                <div className="grid gap-4 lg:grid-cols-2">
                    <BoolField
                        id="backup-enabled"
                        label="Scheduled backups"
                        value={data.enabled}
                        onChange={(value) => form.setData('enabled', value)}
                    />
                    <TextField
                        id="backup-frequency"
                        label="Frequency"
                        value={data.frequency}
                        helper="Cron expression, or @hourly, @daily, @weekly, @monthly, @yearly."
                        error={form.errors.frequency}
                        onChange={(value) => form.setData('frequency', value)}
                    />
                    <TextField
                        id="backup-databases"
                        label="Databases to backup"
                        value={data.databasesToBackup}
                        helper="Leave empty for the default database."
                        error={form.errors.databasesToBackup}
                        onChange={(value) => form.setData('databasesToBackup', value)}
                    />
                    <TextField
                        id="backup-timeout"
                        label="Timeout (seconds)"
                        value={data.timeout}
                        helper="From 60 to 36000."
                        error={form.errors.timeout}
                        onChange={(value) => form.setData('timeout', value)}
                    />
                    <TextField
                        id="backup-missing-days"
                        label="Notify when no backup for (days)"
                        value={data.missingDays}
                        error={form.errors.missingDays}
                        onChange={(value) => form.setData('missingDays', value)}
                    />
                    <div className="grid content-start gap-3">
                        <CheckField
                            id="backup-dump-all"
                            label="Back up all databases"
                            checked={data.dumpAll}
                            onChange={(value) => form.setData('dumpAll', value)}
                        />
                        <CheckField
                            id="backup-save-s3"
                            label="Save to S3"
                            checked={data.saveS3}
                            onChange={(value) => form.setData('saveS3', value)}
                        />
                        {data.saveS3 ? (
                            <CheckField
                                id="backup-disable-local"
                                label="Keep only on S3"
                                helper="Delete the local file after it is uploaded."
                                checked={data.disableLocal}
                                onChange={(value) => form.setData('disableLocal', value)}
                            />
                        ) : null}
                    </div>

                    {data.saveS3 ? (
                        <fieldset className="grid gap-2 lg:col-span-2">
                            <legend className="text-sm font-medium">S3 storages</legend>
                            {storages.length === 0 ? (
                                <p className="text-muted-foreground text-xs">No S3 storage on the root team yet.</p>
                            ) : null}
                            {storages.map((storage) => (
                                <CheckField
                                    key={storage.id}
                                    id={`backup-storage-${storage.id}`}
                                    label={storage.usable ? storage.name : `${storage.name} (not usable)`}
                                    checked={data.s3StorageIds.includes(storage.id)}
                                    onChange={(value) => toggleStorage(storage.id, value)}
                                />
                            ))}
                            {form.errors.s3StorageIds ? (
                                <p className="text-destructive-foreground text-[11px]">{form.errors.s3StorageIds}</p>
                            ) : null}
                        </fieldset>
                    ) : null}

                    <TextField
                        id="backup-amount-local"
                        label="Keep local backups (count)"
                        value={data.amountLocal}
                        error={form.errors.amountLocal}
                        onChange={(value) => form.setData('amountLocal', value)}
                    />
                    <TextField
                        id="backup-days-local"
                        label="Keep local backups (days)"
                        value={data.daysLocal}
                        error={form.errors.daysLocal}
                        onChange={(value) => form.setData('daysLocal', value)}
                    />
                    <TextField
                        id="backup-max-local"
                        label="Max local storage (GB)"
                        value={data.maxLocal}
                        error={form.errors.maxLocal}
                        onChange={(value) => form.setData('maxLocal', value)}
                    />
                    {data.saveS3 ? (
                        <>
                            <TextField
                                id="backup-amount-s3"
                                label="Keep S3 backups (count)"
                                value={data.amountS3}
                                error={form.errors.amountS3}
                                onChange={(value) => form.setData('amountS3', value)}
                            />
                            <TextField
                                id="backup-days-s3"
                                label="Keep S3 backups (days)"
                                value={data.daysS3}
                                error={form.errors.daysS3}
                                onChange={(value) => form.setData('daysS3', value)}
                            />
                            <TextField
                                id="backup-max-s3"
                                label="Max S3 storage (GB)"
                                value={data.maxS3}
                                error={form.errors.maxS3}
                                onChange={(value) => form.setData('maxS3', value)}
                            />
                        </>
                    ) : null}
                </div>
            </Section>
        </form>
    );
}

function DescriptionForm({ database }: { database: NonNullable<Props['database']> }) {
    const form = useForm({ description: database.description });

    return (
        <form
            onSubmit={(event) => {
                event.preventDefault();
                form.patch('/settings/backup/database', { preserveScroll: true });
            }}
        >
            <Section
                title="Coolify database"
                description={`${database.name} (${database.postgresUser})`}
                footer={
                    <Button type="submit" size="sm" disabled={form.processing}>
                        Save
                    </Button>
                }
            >
                <TextField
                    id="backup-description"
                    label="Description"
                    value={form.data.description}
                    error={form.errors.description}
                    onChange={(value) => form.setData('description', value)}
                />
            </Section>
        </form>
    );
}

export default function Backup({
    shell,
    server,
    database,
    schedule,
    storages,
    executions,
    isBackupBeforeUpdateEnabled,
}: Props) {
    return (
        <AppShell shell={shell} title="Settings">
            <div className="flex flex-col gap-5">
                <SettingsTabs active="backup" />

                {!server.functional ? (
                    <Alert variant="destructive">
                        <AlertTitle>The localhost server is not functional</AlertTitle>
                        <AlertDescription>
                            Scheduled backups of the Coolify database stay off until the server is reachable and usable.
                        </AlertDescription>
                    </Alert>
                ) : null}

                <Section title="Before an update">
                    <BoolField
                        id="backup-before-update"
                        label="Back up the database before each update"
                        value={isBackupBeforeUpdateEnabled}
                        onChange={(value) =>
                            router.patch('/settings/backup/before-update', { enabled: value }, { preserveScroll: true })
                        }
                    />
                </Section>

                {database === null ? (
                    <Section
                        title="Coolify database"
                        description="The instance database is not a resource yet. Add it to schedule backups."
                        footer={
                            <Button
                                type="button"
                                size="sm"
                                disabled={!server.functional}
                                onClick={() => router.post('/settings/backup/configure', {})}
                            >
                                Add the Coolify database
                            </Button>
                        }
                    >
                        <p className="text-muted-foreground text-sm">
                            Coolify reads the credentials from the coolify-db container on the localhost server.
                        </p>
                    </Section>
                ) : (
                    <DescriptionForm database={database} />
                )}

                {database !== null && schedule === null ? (
                    <Section
                        title="Schedule"
                        footer={
                            <Button
                                type="button"
                                size="sm"
                                onClick={() => router.post('/settings/backup/configure', {})}
                            >
                                Create a daily schedule
                            </Button>
                        }
                    >
                        <p className="text-muted-foreground text-sm">
                            No backup schedule exists for the Coolify database.
                        </p>
                    </Section>
                ) : null}

                {schedule !== null ? <ScheduleForm schedule={schedule} storages={storages} /> : null}

                {schedule !== null ? (
                    <Section title="Recent backups">
                        {executions.length === 0 ? (
                            <p className="text-muted-foreground text-sm">No backups have run yet.</p>
                        ) : (
                            <ul className="divide-y">
                                {executions.map((execution) => (
                                    <li key={execution.id} className="flex flex-wrap items-center gap-3 py-2 text-sm">
                                        <Badge variant={execution.status === 'success' ? 'default' : 'secondary'}>
                                            {execution.status}
                                        </Badge>
                                        <span>{execution.startedAt}</span>
                                        <span className="text-muted-foreground">{formatSize(execution.size)}</span>
                                        {execution.message !== '' ? (
                                            <span className="text-muted-foreground truncate text-xs">
                                                {execution.message}
                                            </span>
                                        ) : null}
                                        {execution.downloadable ? (
                                            <a
                                                className="text-primary ml-auto text-xs underline"
                                                href={`/download/backup/${execution.id}`}
                                            >
                                                Download
                                            </a>
                                        ) : null}
                                    </li>
                                ))}
                            </ul>
                        )}
                    </Section>
                ) : null}
            </div>
        </AppShell>
    );
}
