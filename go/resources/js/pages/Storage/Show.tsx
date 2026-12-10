import { Link, router, useForm } from '@inertiajs/react';
import { CheckCircle2, Trash2 } from 'lucide-react';
import { useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { Section } from '@/components/settings/fields';
import StorageFields, { type StorageFormData, type StoragePrivateKey } from '@/components/u23/StorageFields';
import U23Tabs from '@/components/u23/Tabs';
import { Badge } from '@/components/ui/badge';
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

interface Endpoint {
    scheme: string;
    host: string;
    port: string;
    path: string;
}

interface Storage {
    uuid: string;
    name: string;
    description: string;
    type: string;
    typeLabel: string;
    isS3: boolean;
    isUsable: boolean;
    endpoint: string;
    endpointParts: Endpoint;
    serverParts: Endpoint;
    bucket: string;
    region: string;
    usePathStyleEndpoint: boolean;
    skipTlsVerification: boolean;
    key: string;
    hasSavedSecret: boolean;
    credentialsHidden: boolean;
    sftpAuth: string;
    privateKeyUuid: string;
    hostKeyFingerprint: string | null;
    canUpdate: boolean;
    canValidate: boolean;
    canDelete: boolean;
}

interface DatabaseSchedule {
    uuid: string;
    databaseName: string;
    link: string;
    scheduleLink: string;
    frequency: string;
    enabled: boolean;
}

interface VolumeSchedule {
    uuid: string;
    targetName: string;
    targetType: string;
    resourceName: string;
    frequency: string;
    enabled: boolean;
}

interface Resources {
    databases: DatabaseSchedule[];
    volumes: VolumeSchedule[];
    storages: { uuid: string; name: string; isUsable: boolean }[];
}

interface Props {
    shell: Shell;
    storage: Storage;
    tab: 'general' | 'resources' | 'danger';
    privateKeys?: StoragePrivateKey[];
    resources?: Resources;
    backupCount?: number;
}

function initialForm(storage: Storage): StorageFormData {
    const parts = storage.type === 'sftp' || storage.type === 'ftps' ? storage.serverParts : storage.endpointParts;
    return {
        type: storage.type,
        name: storage.name,
        description: storage.description,
        scheme: storage.endpointParts.scheme,
        host: parts.host,
        port: parts.port,
        path: parts.path,
        endpointChanged: false,
        bucket: storage.bucket,
        region: storage.region,
        key: storage.key,
        secret: '',
        usePathStyleEndpoint: storage.usePathStyleEndpoint,
        skipTlsVerification: storage.skipTlsVerification,
        sftpAuth: storage.sftpAuth,
        privateKeyUuid: storage.privateKeyUuid,
    };
}

export default function StorageShow({ shell, storage, tab, privateKeys = [], resources, backupCount = 0 }: Props) {
    const base = `/storages/${storage.uuid}`;
    const tabs = [
        { key: 'general', label: 'General', href: base },
        { key: 'resources', label: 'Resources', href: `${base}/resources` },
        { key: 'danger', label: 'Danger Zone', href: `${base}/danger` },
    ];

    return (
        <AppShell
            shell={shell}
            title={storage.name}
            breadcrumb={[
                { label: 'Storage', href: '/storages' },
                { label: storage.name, href: base },
            ]}
        >
            <div className="flex flex-col gap-5">
                <header>
                    <div className="flex flex-wrap items-center gap-2">
                        <h1 className="text-2xl font-semibold tracking-tight">{storage.name}</h1>
                        <Badge variant="outline">{storage.typeLabel}</Badge>
                        {storage.isUsable ? (
                            <Badge variant="outline" className="border-success/40 text-success">
                                Connected
                            </Badge>
                        ) : (
                            <Badge variant="destructive">Not usable</Badge>
                        )}
                    </div>
                    <p className="text-muted-foreground mt-1 text-[13px]">
                        {storage.description ||
                            `${storage.isS3 ? 'S3-compatible' : storage.typeLabel} backup destination`}
                    </p>
                </header>
                <U23Tabs label="Storage" active={tab} tabs={tabs} />

                {tab === 'general' ? <General storage={storage} privateKeys={privateKeys} /> : null}
                {tab === 'resources' && resources ? <Schedules storage={storage} resources={resources} /> : null}
                {tab === 'danger' ? <Danger storage={storage} backupCount={backupCount} /> : null}
            </div>
        </AppShell>
    );
}

function General({ storage, privateKeys }: { storage: Storage; privateKeys: StoragePrivateKey[] }) {
    const form = useForm<StorageFormData>(initialForm(storage));
    const [pathStyleTouched, setPathStyleTouched] = useState(storage.usePathStyleEndpoint !== true && storage.isS3);
    const base = `/storages/${storage.uuid}`;
    const readOnly = !storage.canUpdate;

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.patch(base, { preserveScroll: true });
    };
    const test = () => {
        form.post(`${base}/test`, { preserveScroll: true });
    };

    return (
        <form onSubmit={submit}>
            <Section
                title="General"
                description={`${storage.isS3 ? 'S3-compatible destination' : `${storage.typeLabel} destination`} used by database and volume backups.`}
                actions={
                    storage.canValidate ? (
                        <Button type="button" size="sm" variant="outline" onClick={test} disabled={form.processing}>
                            <CheckCircle2 aria-hidden="true" className="size-3.5" />
                            Validate connection
                        </Button>
                    ) : null
                }
                footer={
                    storage.canUpdate ? (
                        <Button type="submit" disabled={form.processing}>
                            Save
                        </Button>
                    ) : null
                }
            >
                {storage.credentialsHidden ? (
                    <p className="text-muted-foreground mb-4 text-[12px]">
                        Credentials are hidden. Only team administrators can view or change them.
                    </p>
                ) : null}
                <StorageFields
                    idPrefix="storage-edit"
                    data={form.data}
                    errors={form.errors}
                    setData={form.setData}
                    privateKeys={privateKeys}
                    hasSavedSecret={storage.hasSavedSecret}
                    disabled={readOnly}
                    pathStyleTouched={pathStyleTouched}
                    onPathStyleTouched={() => setPathStyleTouched(true)}
                />
                {storage.type === 'sftp' ? (
                    <div className="mt-4 flex flex-wrap items-end gap-2">
                        <div className="grid min-w-64 flex-1 gap-1.5">
                            <Label htmlFor="storage-host-key">Host key fingerprint</Label>
                            <Input
                                id="storage-host-key"
                                readOnly
                                value={
                                    storage.hostKeyFingerprint ?? 'Not saved yet. Validate the connection to save it.'
                                }
                            />
                            <p className="text-muted-foreground text-[11px]">
                                Coolify saves the host key of the server when you validate the connection, and refuses
                                the server when the key changes. Backups do not save a new key. Reset it only when you
                                know why the key changed.
                            </p>
                        </div>
                        {storage.canUpdate && storage.hostKeyFingerprint ? (
                            <Button
                                type="button"
                                variant="outline"
                                onClick={() => router.post(`${base}/reset-host-key`, {}, { preserveScroll: true })}
                            >
                                Reset host key
                            </Button>
                        ) : null}
                    </div>
                ) : null}
            </Section>
        </form>
    );
}

function Schedules({ storage, resources }: { storage: Storage; resources: Resources }) {
    const [targets, setTargets] = useState<Record<string, string>>({});
    const [removing, setRemoving] = useState<{ kind: string; uuid: string } | null>(null);
    const base = `/storages/${storage.uuid}/schedules`;
    const empty = resources.databases.length === 0 && resources.volumes.length === 0;

    const move = (kind: string, uuid: string) => {
        router.post(`${base}/${kind}/${uuid}/move`, { storageUuid: targets[uuid] ?? '' }, { preserveScroll: true });
    };
    const remove = () => {
        if (!removing) {
            return;
        }
        router.post(
            `${base}/${removing.kind}/${removing.uuid}/disable`,
            {},
            { preserveScroll: true, onSuccess: () => setRemoving(null) },
        );
    };

    const picker = (kind: string, uuid: string) => (
        <div className="flex items-center gap-2">
            <select
                aria-label="Move to storage"
                value={targets[uuid] ?? storage.uuid}
                disabled={!storage.canUpdate}
                onChange={(event) => setTargets({ ...targets, [uuid]: event.target.value })}
                className="border-input h-8 min-w-0 flex-1 rounded-md border bg-transparent px-2 text-xs"
            >
                {resources.storages.map((option) => (
                    <option key={option.uuid} value={option.uuid} disabled={!option.isUsable}>
                        {option.name}
                        {option.isUsable ? '' : ' (unusable)'}
                    </option>
                ))}
            </select>
            {storage.canUpdate ? (
                <>
                    <Button type="button" size="sm" variant="outline" onClick={() => move(kind, uuid)}>
                        Move
                    </Button>
                    <Button
                        type="button"
                        size="sm"
                        variant="ghost"
                        aria-label="Remove this storage from the backup schedule"
                        onClick={() => setRemoving({ kind, uuid })}
                    >
                        <Trash2 aria-hidden="true" className="text-destructive size-3.5" />
                    </Button>
                </>
            ) : null}
        </div>
    );

    return (
        <Section title="Backup schedules" description="Schedules currently writing backup data to this storage.">
            {empty ? (
                <p className="text-muted-foreground py-4 text-center text-[13px]">
                    No backup schedules use this storage. Select this storage from a database or volume backup schedule
                    to see it here.
                </p>
            ) : (
                <ul className="divide-y">
                    {resources.databases.map((schedule) => (
                        <li
                            key={schedule.uuid}
                            className="grid items-center gap-3 py-3 lg:grid-cols-[minmax(0,1.2fr)_8rem_6rem_minmax(0,1.4fr)]"
                        >
                            <div className="min-w-0">
                                {schedule.link ? (
                                    <Link
                                        href={schedule.link}
                                        className="truncate text-[13px] font-medium hover:underline"
                                    >
                                        {schedule.databaseName}
                                    </Link>
                                ) : (
                                    <span className="truncate text-[13px] font-medium">{schedule.databaseName}</span>
                                )}
                                <p className="text-muted-foreground text-[11px]">Database backup</p>
                            </div>
                            <span className="text-muted-foreground font-mono text-[12px]">{schedule.frequency}</span>
                            <Badge variant={schedule.enabled ? 'default' : 'outline'}>
                                {schedule.enabled ? 'Enabled' : 'Disabled'}
                            </Badge>
                            {picker('database', schedule.uuid)}
                        </li>
                    ))}
                    {resources.volumes.map((schedule) => (
                        <li
                            key={schedule.uuid}
                            className="grid items-center gap-3 py-3 lg:grid-cols-[minmax(0,1.2fr)_8rem_6rem_minmax(0,1.4fr)]"
                        >
                            <div className="min-w-0">
                                <p className="truncate text-[13px] font-medium">{schedule.targetName}</p>
                                <p className="text-muted-foreground truncate text-[11px]">
                                    {schedule.targetType}
                                    {schedule.resourceName ? ` · ${schedule.resourceName}` : ''}
                                </p>
                            </div>
                            <span className="text-muted-foreground font-mono text-[12px]">{schedule.frequency}</span>
                            <Badge variant={schedule.enabled ? 'default' : 'outline'}>
                                {schedule.enabled ? 'Enabled' : 'Disabled'}
                            </Badge>
                            {picker('volume', schedule.uuid)}
                        </li>
                    ))}
                </ul>
            )}

            <Dialog open={removing !== null} onOpenChange={(open) => !open && setRemoving(null)}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Remove this storage from the backup schedule?</DialogTitle>
                        <DialogDescription>
                            Backups from this schedule will no longer be uploaded to this storage. S3 backup turns off
                            when no other storage remains.
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setRemoving(null)}>
                            Cancel
                        </Button>
                        <Button variant="destructive" onClick={remove}>
                            Remove storage
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </Section>
    );
}

function Danger({ storage, backupCount }: { storage: Storage; backupCount: number }) {
    const [confirming, setConfirming] = useState(false);
    const [typed, setTyped] = useState('');
    const remove = () => {
        router.delete(`/storages/${storage.uuid}`);
    };

    return (
        <Section title="Danger zone" description="Destructive actions for this storage destination cannot be undone.">
            <div className="flex flex-wrap items-start justify-between gap-4">
                <div className="max-w-xl text-[13px]">
                    <p>
                        Permanently delete <strong>{storage.name}</strong> from Coolify. Existing objects in the bucket
                        are not deleted.
                    </p>
                    <ul className="text-muted-foreground mt-2 list-disc space-y-1 pl-4 text-xs">
                        <li>Backup schedules pointing at this storage will stop writing to it.</li>
                        {backupCount > 0 ? (
                            <li>{backupCount} backup schedule(s) currently use this destination.</li>
                        ) : null}
                        <li>Contents on the provider are left untouched.</li>
                        <li>This storage destination cannot be restored from Coolify after deletion.</li>
                    </ul>
                    {!storage.canDelete ? (
                        <p className="text-destructive-foreground mt-3 text-xs">
                            Insufficient permissions. Contact a team administrator if this storage must be deleted.
                        </p>
                    ) : null}
                </div>
                <Button variant="destructive" disabled={!storage.canDelete} onClick={() => setConfirming(true)}>
                    Delete
                </Button>
            </div>

            <Dialog open={confirming} onOpenChange={setConfirming}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Confirm Storage Deletion?</DialogTitle>
                        <DialogDescription>
                            The selected storage location will be permanently deleted from Coolify.
                            {backupCount > 0
                                ? ` ${backupCount} backup schedule(s) will stop saving to it. Existing objects in this storage will not be deleted.`
                                : ''}
                        </DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-1.5">
                        <Label htmlFor="storage-delete-confirm">Enter the storage name to confirm</Label>
                        <Input
                            id="storage-delete-confirm"
                            value={typed}
                            placeholder={storage.name}
                            onChange={(event) => setTyped(event.target.value)}
                        />
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setConfirming(false)}>
                            Cancel
                        </Button>
                        <Button variant="destructive" disabled={typed !== storage.name} onClick={remove}>
                            Permanently Delete
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </Section>
    );
}
