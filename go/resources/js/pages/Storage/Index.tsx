import { Link, useForm } from '@inertiajs/react';
import { HardDrive, Plus } from 'lucide-react';
import { useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { SelectField } from '@/components/settings/fields';
import StorageFields, { type StorageFormData, type StoragePrivateKey } from '@/components/u23/StorageFields';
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

interface StorageRow {
    uuid: string;
    name: string;
    description: string;
    typeLabel: string;
    isUsable: boolean;
}

interface Props {
    shell: Shell;
    storages: StorageRow[];
    canCreate: boolean;
    types: { value: string; label: string }[];
    privateKeys: StoragePrivateKey[];
}

const emptyForm: StorageFormData = {
    type: 's3',
    name: '',
    description: '',
    scheme: 'https',
    host: '',
    port: '',
    path: '',
    endpointChanged: false,
    bucket: '',
    region: 'us-east-1',
    key: '',
    secret: '',
    usePathStyleEndpoint: true,
    skipTlsVerification: false,
    sftpAuth: 'password',
    privateKeyUuid: '',
};

export default function StorageIndex({ shell, storages, canCreate, types, privateKeys }: Props) {
    const [creating, setCreating] = useState(false);
    const [pathStyleTouched, setPathStyleTouched] = useState(false);
    const [search, setSearch] = useState('');
    const form = useForm<StorageFormData>(emptyForm);

    const query = search.trim().toLowerCase();
    const rows = storages.filter(
        (row) =>
            query === '' ||
            [row.name, row.description, row.typeLabel, row.isUsable ? 'connected' : 'not usable'].some((value) =>
                value.toLowerCase().includes(query),
            ),
    );

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.post('/storages', { preserveScroll: true });
    };

    const changeType = (type: string) => {
        form.setData({ ...emptyForm, type, name: form.data.name, description: form.data.description });
        form.clearErrors();
        setPathStyleTouched(false);
    };

    return (
        <AppShell shell={shell} title="Storage">
            <div className="flex flex-col gap-5">
                <header className="flex flex-wrap items-start justify-between gap-3">
                    <div>
                        <h1 className="text-2xl font-semibold tracking-tight">Storage</h1>
                        <p className="text-muted-foreground mt-1 text-[13px]">
                            {storages.length} {storages.length === 1 ? 'storage destination' : 'storage destinations'}{' '}
                            for backups
                        </p>
                    </div>
                    {canCreate ? (
                        <Button size="sm" onClick={() => setCreating(true)}>
                            <Plus aria-hidden="true" className="size-3.5" />
                            New storage
                        </Button>
                    ) : null}
                </header>

                {storages.length === 0 ? (
                    <div className="bg-card rounded-xl border p-8 text-center">
                        <HardDrive aria-hidden="true" className="text-muted-foreground mx-auto size-6" />
                        <h2 className="mt-3 text-[13px] font-semibold">No storage yet</h2>
                        <p className="text-muted-foreground mx-auto mt-1 max-w-md text-[12px]">
                            Add an S3-compatible, SFTP, FTPS, or WebDAV destination to store backups outside your
                            servers.
                        </p>
                    </div>
                ) : (
                    <section className="bg-card rounded-xl border">
                        <div className="border-b p-3">
                            <Input
                                type="search"
                                aria-label="Search storages"
                                placeholder="Search storages"
                                className="max-w-sm"
                                value={search}
                                onChange={(event) => setSearch(event.target.value)}
                            />
                        </div>
                        {rows.length === 0 ? (
                            <p className="text-muted-foreground p-6 text-center text-[13px]">
                                No storages match your search.
                            </p>
                        ) : (
                            <ul className="divide-y">
                                {rows.map((row) => (
                                    <li key={row.uuid}>
                                        <Link
                                            href={`/storages/${row.uuid}`}
                                            className="hover:bg-muted/50 grid min-h-14 grid-cols-[minmax(0,1fr)_auto] items-center gap-3 px-4 py-2.5 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_6rem_7rem]"
                                        >
                                            <span className="truncate text-[13px] font-semibold">{row.name}</span>
                                            <span className="text-muted-foreground hidden truncate text-[12px] sm:block">
                                                {row.description}
                                            </span>
                                            <span className="hidden sm:block">
                                                <Badge variant="outline">{row.typeLabel}</Badge>
                                            </span>
                                            {row.isUsable ? (
                                                <Badge variant="outline" className="border-success/40 text-success">
                                                    Connected
                                                </Badge>
                                            ) : (
                                                <Badge variant="destructive">Not usable</Badge>
                                            )}
                                        </Link>
                                    </li>
                                ))}
                            </ul>
                        )}
                    </section>
                )}
            </div>

            <Dialog open={creating} onOpenChange={setCreating}>
                <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-2xl">
                    <DialogHeader>
                        <DialogTitle>New Storage</DialogTitle>
                        <DialogDescription>
                            Coolify tests the connection before it saves the storage. Read the{' '}
                            <a
                                className="underline"
                                href="https://coolify.io/docs/knowledge-base/s3/introduction"
                                target="_blank"
                                rel="noreferrer"
                            >
                                Coolify docs
                            </a>{' '}
                            for details.
                        </DialogDescription>
                    </DialogHeader>
                    <form onSubmit={submit} className="flex flex-col gap-4">
                        <SelectField
                            id="storage-create-type"
                            label="Type"
                            className="sm:max-w-64"
                            value={form.data.type}
                            error={form.errors.type}
                            options={types}
                            onChange={changeType}
                        />
                        <StorageFields
                            idPrefix="storage-create"
                            data={form.data}
                            errors={form.errors}
                            setData={form.setData}
                            privateKeys={privateKeys}
                            pathStyleTouched={pathStyleTouched}
                            onPathStyleTouched={() => setPathStyleTouched(true)}
                        />
                        <DialogFooter>
                            <Button type="button" variant="outline" onClick={() => setCreating(false)}>
                                Cancel
                            </Button>
                            <Button type="submit" disabled={form.processing}>
                                {form.processing ? 'Validating...' : 'Validate Connection & Continue'}
                            </Button>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>
        </AppShell>
    );
}
