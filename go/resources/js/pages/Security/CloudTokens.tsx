import { router, useForm } from '@inertiajs/react';
import { CheckCircle2, KeyRound, Plus, Settings, Trash2 } from 'lucide-react';
import { useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import SecurityTabs from '@/components/security/SecurityTabs';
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

interface CloudToken {
    uuid: string;
    name: string;
    provider: string;
    providerName: string;
    description: string | null;
    serversCount: number;
    createdAt: string | null;
    canView: boolean;
    canUpdate: boolean;
    canDelete: boolean;
}

interface Props {
    shell: Shell;
    tokens: CloudToken[];
    providers: { value: string; label: string }[];
    canCreate: boolean;
    openUuid: string;
}

interface CreateForm {
    provider: string;
    name: string;
    token: string;
    description: string;
}

interface EditForm {
    name: string;
    description: string;
}

const consoleUrls: Record<string, string> = {
    hetzner: 'https://console.hetzner.com/projects',
    digitalocean: 'https://cloud.digitalocean.com/account/api/tokens',
    vultr: 'https://console.vultr.com/user/apiaccess/',
    hostinger: 'https://hpanel.hostinger.com/profile/api',
};

const emptyCreateForm = (): CreateForm => ({
    provider: 'hetzner',
    name: '',
    token: '',
    description: '',
});

export default function CloudTokens({ shell, tokens, providers, canCreate, openUuid }: Props) {
    const [creating, setCreating] = useState(false);
    const [editing, setEditing] = useState<CloudToken | null>(
        () => tokens.find((token) => token.uuid === openUuid) ?? null,
    );
    const [deleting, setDeleting] = useState<CloudToken | null>(null);
    const [deleteConfirmation, setDeleteConfirmation] = useState('');

    const createForm = useForm<CreateForm>(emptyCreateForm());
    const editForm = useForm<EditForm>({
        name: editing?.name ?? '',
        description: editing?.description ?? '',
    });

    const openCreate = () => {
        createForm.reset();
        createForm.setData(emptyCreateForm());
        createForm.clearErrors();
        setCreating(true);
    };

    const openEdit = (token: CloudToken) => {
        editForm.setData({ name: token.name, description: token.description ?? '' });
        editForm.clearErrors();
        setEditing(token);
    };

    const submitCreate = (event: FormEvent) => {
        event.preventDefault();
        createForm.post('/security/cloud-tokens', {
            preserveScroll: true,
            onSuccess: () => {
                setCreating(false);
                createForm.reset();
            },
        });
    };

    const submitEdit = (event: FormEvent) => {
        event.preventDefault();
        if (!editing) {
            return;
        }
        editForm.patch(`/security/cloud-tokens/${editing.uuid}`, {
            preserveScroll: true,
            onSuccess: () => setEditing(null),
        });
    };

    const validateToken = () => {
        if (!editing) {
            return;
        }
        router.post(`/security/cloud-tokens/${editing.uuid}/validate`, {}, { preserveScroll: true });
    };

    const deleteToken = () => {
        if (!deleting) {
            return;
        }
        router.delete(`/security/cloud-tokens/${deleting.uuid}`, {
            preserveScroll: true,
            onSuccess: () => {
                setDeleting(null);
                setDeleteConfirmation('');
            },
        });
    };

    const provider = createForm.data.provider;

    return (
        <AppShell shell={shell} title="Cloud Tokens">
            <div className="flex flex-col gap-5">
                <SecurityTabs active="cloud-tokens" />

                <section className="bg-card rounded-xl border">
                    <header className="flex items-center justify-between gap-3 border-b px-4 py-3">
                        <div>
                            <h2 className="text-[13px] font-semibold">Cloud tokens</h2>
                            <p className="text-muted-foreground text-[11px]">
                                Provider credentials used to provision cloud servers.
                            </p>
                        </div>
                        {canCreate ? (
                            <Button size="sm" onClick={openCreate}>
                                <Plus aria-hidden="true" className="size-3.5" />
                                New token
                            </Button>
                        ) : null}
                    </header>

                    {tokens.length === 0 ? (
                        <div className="flex min-h-36 flex-col items-center justify-center p-6 text-center">
                            <KeyRound aria-hidden="true" className="text-muted-foreground/60 size-6" />
                            <h2 className="mt-3 text-[13px] font-semibold">No cloud tokens</h2>
                            <p className="text-muted-foreground mt-1 text-[12px]">
                                Add a provider token to provision new cloud servers.
                            </p>
                        </div>
                    ) : (
                        <ul className="divide-y">
                            {tokens.map((token) => (
                                <li
                                    key={token.uuid}
                                    className="grid min-h-14 grid-cols-[minmax(0,1fr)_7rem_2rem] items-center gap-3 px-4 py-2.5 sm:grid-cols-[minmax(0,1fr)_7rem_minmax(0,1fr)_2rem]"
                                >
                                    <h3 className="truncate text-[13px] font-semibold">{token.name}</h3>
                                    <div className="flex justify-center">
                                        <Badge variant="outline" className="text-[10px]">
                                            {token.providerName}
                                        </Badge>
                                    </div>
                                    <p className="text-muted-foreground hidden truncate text-[12px] sm:block">
                                        {token.description || '-'}
                                    </p>
                                    <div className="flex justify-end">
                                        <button
                                            type="button"
                                            aria-label={`Edit ${token.name}`}
                                            className="hover:bg-accent inline-flex size-7 items-center justify-center rounded-md"
                                            onClick={() => openEdit(token)}
                                        >
                                            <Settings aria-hidden="true" className="size-3.5" />
                                        </button>
                                    </div>
                                </li>
                            ))}
                        </ul>
                    )}
                </section>
            </div>

            <Dialog open={creating} onOpenChange={setCreating}>
                <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
                    <DialogHeader>
                        <DialogTitle>New Cloud Token</DialogTitle>
                        <DialogDescription>Validate a provider token and add it to this team.</DialogDescription>
                    </DialogHeader>
                    <form onSubmit={submitCreate} className="flex flex-col gap-4">
                        <div className="grid gap-4 sm:grid-cols-2">
                            <div className="grid gap-1.5">
                                <Label htmlFor="u17b-provider">Provider</Label>
                                <select
                                    id="u17b-provider"
                                    value={provider}
                                    onChange={(event) => createForm.setData('provider', event.target.value)}
                                    className="border-input h-9 rounded-md border bg-transparent px-3 text-sm"
                                >
                                    {providers.map((option) => (
                                        <option key={option.value} value={option.value}>
                                            {option.label}
                                        </option>
                                    ))}
                                </select>
                                {createForm.errors.provider ? (
                                    <p className="text-destructive-foreground text-[11px]">
                                        {createForm.errors.provider}
                                    </p>
                                ) : null}
                            </div>
                            <div className="grid gap-1.5">
                                <Label htmlFor="u17b-name">Token name</Label>
                                <Input
                                    id="u17b-name"
                                    value={createForm.data.name}
                                    placeholder="Production token"
                                    onChange={(event) => createForm.setData('name', event.target.value)}
                                />
                                {createForm.errors.name ? (
                                    <p className="text-destructive-foreground text-[11px]">{createForm.errors.name}</p>
                                ) : null}
                            </div>
                            <div className="grid gap-1.5">
                                <Label htmlFor="u17b-token">API token</Label>
                                <Input
                                    id="u17b-token"
                                    type="password"
                                    value={createForm.data.token}
                                    placeholder="Paste the provider token"
                                    onChange={(event) => createForm.setData('token', event.target.value)}
                                />
                                {createForm.errors.token ? (
                                    <p className="text-destructive-foreground text-[11px]">{createForm.errors.token}</p>
                                ) : null}
                            </div>
                            <div className="grid gap-1.5 sm:col-span-2">
                                <Label htmlFor="u17b-description">Description</Label>
                                <textarea
                                    id="u17b-description"
                                    rows={3}
                                    value={createForm.data.description}
                                    placeholder="Optional notes about where this token is used"
                                    className="border-input min-h-20 rounded-md border bg-transparent px-3 py-2 text-sm"
                                    onChange={(event) => createForm.setData('description', event.target.value)}
                                />
                                {createForm.errors.description ? (
                                    <p className="text-destructive-foreground text-[11px]">
                                        {createForm.errors.description}
                                    </p>
                                ) : null}
                            </div>
                        </div>
                        <p className="bg-muted/40 text-muted-foreground rounded-lg border p-3 text-[11px] leading-5">
                            Create the token in the{' '}
                            <a
                                href={consoleUrls[provider] ?? consoleUrls.hetzner}
                                target="_blank"
                                rel="noreferrer"
                                className="text-foreground font-medium underline"
                            >
                                {providers.find((option) => option.value === provider)?.label ?? provider} console
                            </a>
                            .
                        </p>
                        <DialogFooter>
                            <Button type="button" variant="outline" onClick={() => setCreating(false)}>
                                Cancel
                            </Button>
                            <Button type="submit" disabled={createForm.processing}>
                                Validate and add
                            </Button>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>

            <Dialog open={editing !== null} onOpenChange={(open) => !open && setEditing(null)}>
                <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-xl">
                    <DialogHeader>
                        <DialogTitle>Edit Cloud Token</DialogTitle>
                        <DialogDescription>Rename the token, describe where it is used, or check it.</DialogDescription>
                    </DialogHeader>
                    <form onSubmit={submitEdit} className="flex flex-col gap-4">
                        <div className="grid gap-4 sm:grid-cols-2">
                            <div className="grid gap-1.5">
                                <Label htmlFor="u17b-edit-name">Name</Label>
                                <Input
                                    id="u17b-edit-name"
                                    value={editForm.data.name}
                                    onChange={(event) => editForm.setData('name', event.target.value)}
                                />
                                {editForm.errors.name ? (
                                    <p className="text-destructive-foreground text-[11px]">{editForm.errors.name}</p>
                                ) : null}
                            </div>
                            <div className="grid gap-1.5">
                                <Label htmlFor="u17b-edit-description">Description</Label>
                                <Input
                                    id="u17b-edit-description"
                                    value={editForm.data.description}
                                    onChange={(event) => editForm.setData('description', event.target.value)}
                                />
                                {editForm.errors.description ? (
                                    <p className="text-destructive-foreground text-[11px]">
                                        {editForm.errors.description}
                                    </p>
                                ) : null}
                            </div>
                            <div className="grid gap-1.5">
                                <Label>Provider</Label>
                                <Input readOnly value={editing?.providerName ?? ''} />
                            </div>
                            <div className="grid gap-1.5">
                                <Label>Created</Label>
                                <Input readOnly value={editing?.createdAt ?? ''} />
                            </div>
                            <p className="text-muted-foreground text-[11px] sm:col-span-2">
                                {editing && editing.serversCount > 0
                                    ? `${editing.serversCount} server(s) use this token.`
                                    : 'No server uses this token.'}
                            </p>
                        </div>
                        <DialogFooter className="items-center justify-between">
                            <div className="flex items-center gap-2">
                                {editing?.canDelete ? (
                                    <Button
                                        type="button"
                                        variant="destructive"
                                        onClick={() => {
                                            setDeleting(editing);
                                            setDeleteConfirmation('');
                                            setEditing(null);
                                        }}
                                    >
                                        <Trash2 aria-hidden="true" className="size-3.5" />
                                        Delete
                                    </Button>
                                ) : null}
                                {editing?.canView ? (
                                    <Button type="button" variant="outline" onClick={validateToken}>
                                        <CheckCircle2 aria-hidden="true" className="size-3.5" />
                                        Validate
                                    </Button>
                                ) : null}
                            </div>
                            <div className="flex gap-2">
                                <Button type="button" variant="outline" onClick={() => setEditing(null)}>
                                    Cancel
                                </Button>
                                <Button type="submit" disabled={editForm.processing || !editing?.canUpdate}>
                                    Save changes
                                </Button>
                            </div>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>

            <Dialog
                open={deleting !== null}
                onOpenChange={(open) => {
                    if (!open) {
                        setDeleting(null);
                        setDeleteConfirmation('');
                    }
                }}
            >
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Confirm Token Deletion?</DialogTitle>
                        <DialogDescription>
                            This cloud provider token will be permanently deleted. Servers using this token will need to
                            be reconfigured.
                        </DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-1.5">
                        <Label htmlFor="u17b-delete-confirmation">Token name</Label>
                        <p className="text-muted-foreground text-[11px]">Enter {deleting?.name} to confirm deletion.</p>
                        <Input
                            id="u17b-delete-confirmation"
                            value={deleteConfirmation}
                            onChange={(event) => setDeleteConfirmation(event.target.value)}
                            autoComplete="off"
                        />
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setDeleting(null)}>
                            Cancel
                        </Button>
                        <Button
                            variant="destructive"
                            disabled={deleteConfirmation !== deleting?.name}
                            onClick={deleteToken}
                        >
                            Delete token
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </AppShell>
    );
}
