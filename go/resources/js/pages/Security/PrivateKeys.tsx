import { router, useForm } from '@inertiajs/react';
import { ChevronDown, KeyRound, Plus, Trash2 } from 'lucide-react';
import { useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import SecurityTabs from '@/components/security/SecurityTabs';
import { Badge } from '@/components/ui/badge';
import { Button, buttonVariants } from '@/components/ui/button';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuSeparator,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

interface Usage {
    type: string;
    name: string;
    url: string | null;
}

interface RotationServer {
    name: string;
    status: string;
    message: string;
    reachable: boolean;
    transferred: boolean;
}

interface Rotation {
    running: boolean;
    status: string;
    error: string;
    newKeyName: string;
    hasServers: boolean;
    usedByOthers: boolean;
    rows: RotationServer[];
}

interface PrivateKey {
    uuid: string;
    name: string;
    description: string | null;
    isGitRelated: boolean;
    publicKey: string;
    fingerprint: string | null;
    keyType: string;
    keyBits: number;
    isWeak: boolean;
    isInUse: boolean;
    canView: boolean;
    canUpdate: boolean;
    canDelete: boolean;
    usageCounts: Record<string, number>;
    usageRows: Usage[];
    usageMatches: number;
    rotation: Rotation;
}

interface Props {
    shell: Shell;
    keys: PrivateKey[];
    canCreate: boolean;
    keyTypes: { value: string; label: string }[];
    skipPassword: boolean;
}

interface CreateForm {
    name: string;
    description: string;
    value: string;
}

interface UpdateForm {
    name: string;
    description: string;
    newPrivateKey: string;
    isGitRelated: boolean;
}

export default function PrivateKeys({ shell, keys, canCreate, keyTypes }: Props) {
    const [creating, setCreating] = useState(false);
    const [selectedUuid, setSelectedUuid] = useState<string | null>(null);
    const [cleaning, setCleaning] = useState(false);
    const [deleting, setDeleting] = useState<PrivateKey | null>(null);
    const [rotating, setRotating] = useState<PrivateKey | null>(null);
    const [keyType, setKeyType] = useState('ed25519');

    const selected = keys.find((key) => key.uuid === selectedUuid) ?? null;

    const createForm = useForm<CreateForm>({ name: '', description: '', value: '' });
    const updateForm = useForm<UpdateForm>({ name: '', description: '', newPrivateKey: '', isGitRelated: false });

    const openEditor = (key: PrivateKey) => {
        updateForm.setData({
            name: key.name,
            description: key.description ?? '',
            newPrivateKey: '',
            isGitRelated: key.isGitRelated,
        });
        updateForm.clearErrors();
        setSelectedUuid(key.uuid);
    };

    const generate = (type: string) => {
        router.post('/security/private-key/generate', { type }, { preserveScroll: true });
    };

    const submitCreate = (event: FormEvent) => {
        event.preventDefault();
        createForm.post('/security/private-key', {
            preserveScroll: true,
            onSuccess: () => {
                setCreating(false);
                createForm.reset();
            },
        });
    };

    const submitUpdate = (event: FormEvent) => {
        event.preventDefault();
        if (!selected) {
            return;
        }
        updateForm.patch(`/security/private-key/${selected.uuid}`, {
            preserveScroll: true,
            onSuccess: () => setSelectedUuid(null),
        });
    };

    const cleanup = () => {
        router.post(
            '/security/private-key/cleanup',
            {},
            {
                preserveScroll: true,
                onSuccess: () => setCleaning(false),
            },
        );
    };

    const remove = () => {
        if (!deleting) {
            return;
        }
        router.delete(`/security/private-key/${deleting.uuid}`, {
            preserveScroll: true,
            onSuccess: () => setDeleting(null),
        });
    };

    const rotate = () => {
        if (!rotating) {
            return;
        }
        router.post(
            `/security/private-key/${rotating.uuid}/rotate`,
            { keyType },
            {
                preserveScroll: true,
                onSuccess: () => setRotating(null),
            },
        );
    };

    return (
        <AppShell shell={shell} title="Private Keys">
            <div className="flex flex-col gap-5">
                <SecurityTabs active="private-key" />

                <section className="bg-card rounded-xl border">
                    <header className="flex flex-wrap items-center justify-between gap-3 border-b px-4 py-3">
                        <div>
                            <h2 className="text-[13px] font-semibold">Private keys</h2>
                            <p className="text-muted-foreground text-[11px]">
                                SSH keys used to connect servers and private repositories.
                            </p>
                        </div>
                        {canCreate ? (
                            <div className="flex flex-wrap items-center gap-2">
                                <Button variant="destructive" size="sm" onClick={() => setCleaning(true)}>
                                    <Trash2 aria-hidden="true" className="size-3.5" />
                                    Delete unused keys
                                </Button>
                                <DropdownMenu>
                                    <DropdownMenuTrigger className={buttonVariants({ size: 'sm' })}>
                                        <Plus aria-hidden="true" className="size-3.5" />
                                        New private key
                                        <ChevronDown aria-hidden="true" className="size-3 opacity-60" />
                                    </DropdownMenuTrigger>
                                    <DropdownMenuContent align="end">
                                        <DropdownMenuItem onClick={() => generate('ed25519')}>
                                            <KeyRound aria-hidden="true" className="size-3.5 opacity-70" />
                                            Generate ED25519
                                        </DropdownMenuItem>
                                        <DropdownMenuItem onClick={() => generate('rsa')}>
                                            <KeyRound aria-hidden="true" className="size-3.5 opacity-70" />
                                            Generate RSA
                                        </DropdownMenuItem>
                                        <DropdownMenuSeparator />
                                        <DropdownMenuItem onClick={() => setCreating(true)}>
                                            <Plus aria-hidden="true" className="size-3.5 opacity-70" />
                                            Add manually
                                        </DropdownMenuItem>
                                    </DropdownMenuContent>
                                </DropdownMenu>
                            </div>
                        ) : null}
                    </header>

                    {keys.length === 0 ? (
                        <p className="text-muted-foreground p-6 text-center text-[13px]">
                            No private keys yet. Generate or add an SSH key to connect Coolify to servers and private
                            repositories.
                        </p>
                    ) : (
                        <ul className="divide-y">
                            {keys.map((key) => (
                                <li
                                    key={key.uuid}
                                    className="grid min-h-14 grid-cols-[minmax(0,1fr)_auto_auto] items-center gap-3 px-4 py-2.5 sm:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_7rem_4.5rem]"
                                >
                                    <div className="flex min-w-0 items-center gap-3">
                                        <span className="flex size-8 shrink-0 items-center justify-center rounded-lg border bg-muted text-muted-foreground">
                                            <KeyRound aria-hidden="true" className="size-4" />
                                        </span>
                                        <div className="flex min-w-0 flex-col items-start gap-1 sm:flex-row sm:items-center sm:gap-2">
                                            <h3 className="max-w-full truncate text-[13px] font-semibold">
                                                {key.name}
                                            </h3>
                                            {key.isWeak ? <Badge variant="outline">Weak key</Badge> : null}
                                        </div>
                                    </div>
                                    <p className="text-muted-foreground hidden truncate text-[12px] sm:block">
                                        {key.description || '-'}
                                    </p>
                                    <div className="flex justify-center">
                                        {key.isInUse ? (
                                            <Badge className="bg-green-600">In use</Badge>
                                        ) : (
                                            <Badge variant="outline">Unused</Badge>
                                        )}
                                    </div>
                                    <div className="flex justify-end">
                                        <Button
                                            variant="ghost"
                                            size="sm"
                                            aria-label={`Edit ${key.name}`}
                                            onClick={() => openEditor(key)}
                                        >
                                            Edit
                                        </Button>
                                    </div>
                                </li>
                            ))}
                        </ul>
                    )}
                </section>
            </div>

            <Dialog open={creating} onOpenChange={setCreating}>
                <DialogContent className="sm:max-w-2xl">
                    <DialogHeader>
                        <DialogTitle>Add Private Key Manually</DialogTitle>
                        <DialogDescription>Paste an unencrypted OpenSSH or PEM private key.</DialogDescription>
                    </DialogHeader>
                    <form onSubmit={submitCreate} className="flex flex-col gap-4">
                        <div className="grid gap-1.5">
                            <Label htmlFor="u17-key-name">Name</Label>
                            <Input
                                id="u17-key-name"
                                value={createForm.data.name}
                                onChange={(event) => createForm.setData('name', event.target.value)}
                            />
                            {createForm.errors.name ? (
                                <p className="text-destructive-foreground text-[11px]">{createForm.errors.name}</p>
                            ) : null}
                        </div>
                        <div className="grid gap-1.5">
                            <Label htmlFor="u17-key-description">Description</Label>
                            <Input
                                id="u17-key-description"
                                value={createForm.data.description}
                                onChange={(event) => createForm.setData('description', event.target.value)}
                            />
                        </div>
                        <div className="grid gap-1.5">
                            <Label htmlFor="u17-key-value">Private key</Label>
                            <textarea
                                id="u17-key-value"
                                rows={10}
                                value={createForm.data.value}
                                placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
                                onChange={(event) => createForm.setData('value', event.target.value)}
                                className="border-input min-h-40 rounded-md border bg-transparent p-2 font-mono text-xs"
                            />
                            {createForm.errors.value ? (
                                <p className="text-destructive-foreground text-[11px]">{createForm.errors.value}</p>
                            ) : null}
                        </div>
                        <DialogFooter>
                            <Button type="button" variant="outline" onClick={() => setCreating(false)}>
                                Cancel
                            </Button>
                            <Button type="submit" disabled={createForm.processing}>
                                Continue
                            </Button>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>

            <Dialog open={selected !== null} onOpenChange={(open) => !open && setSelectedUuid(null)}>
                <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
                    <DialogHeader>
                        <DialogTitle>Edit Private Key</DialogTitle>
                        <DialogDescription>Identify the key by its public key and fingerprint.</DialogDescription>
                    </DialogHeader>
                    {selected ? (
                        <form onSubmit={submitUpdate} className="flex flex-col gap-4">
                            {selected.isWeak ? (
                                <div className="rounded-lg border border-amber-500/40 bg-amber-500/10 p-3 text-[12px]">
                                    <p className="font-semibold">Weak key</p>
                                    <p>
                                        This {selected.keyType.toUpperCase()} key has {selected.keyBits} bits. Attackers
                                        can break such keys sooner than Ed25519 keys or RSA keys with 3072 bits or more.
                                    </p>
                                </div>
                            ) : null}

                            <div className="grid gap-4 sm:grid-cols-2">
                                <div className="grid gap-1.5">
                                    <Label htmlFor="u17-edit-name">Name</Label>
                                    <Input
                                        id="u17-edit-name"
                                        value={updateForm.data.name}
                                        disabled={!selected.canUpdate}
                                        onChange={(event) => updateForm.setData('name', event.target.value)}
                                    />
                                    {updateForm.errors.name ? (
                                        <p className="text-destructive-foreground text-[11px]">
                                            {updateForm.errors.name}
                                        </p>
                                    ) : null}
                                </div>
                                <div className="grid gap-1.5">
                                    <Label htmlFor="u17-edit-description">Description</Label>
                                    <Input
                                        id="u17-edit-description"
                                        value={updateForm.data.description}
                                        disabled={!selected.canUpdate}
                                        onChange={(event) => updateForm.setData('description', event.target.value)}
                                    />
                                </div>
                                <div className="grid gap-1.5 sm:col-span-2">
                                    <Label htmlFor="u17-public-key">Public key</Label>
                                    <Input
                                        id="u17-public-key"
                                        readOnly
                                        value={selected.publicKey}
                                        className="font-mono text-[11px]"
                                    />
                                    <p className="text-muted-foreground text-[11px]">
                                        Copy this value to ~/.ssh/authorized_keys on the target server.
                                    </p>
                                </div>
                                <div className="grid gap-1.5 sm:col-span-2">
                                    <Label htmlFor="u17-fingerprint">Fingerprint</Label>
                                    <Input
                                        id="u17-fingerprint"
                                        readOnly
                                        value={selected.fingerprint ?? ''}
                                        className="font-mono text-[11px]"
                                    />
                                </div>
                            </div>

                            <SecretField
                                keyUuid={selected.uuid}
                                canUpdate={selected.canUpdate}
                                newPrivateKey={updateForm.data.newPrivateKey}
                                onChangeNewPrivateKey={(value) => updateForm.setData('newPrivateKey', value)}
                                error={updateForm.errors.newPrivateKey}
                            />

                            <div className="grid gap-1.5">
                                <div className="flex items-baseline justify-between gap-3">
                                    <Label>Used by</Label>
                                    {Object.keys(selected.usageCounts).length > 0 ? (
                                        <span className="text-muted-foreground text-[11px]">
                                            {Object.entries(selected.usageCounts)
                                                .map(
                                                    ([type, count]) =>
                                                        `${count} ${type.toLowerCase()}${count === 1 ? '' : 's'}`,
                                                )
                                                .join(' · ')}
                                        </span>
                                    ) : null}
                                </div>
                                {selected.usageMatches === 0 ? (
                                    <p className="text-muted-foreground text-[11px]">Nothing uses this key.</p>
                                ) : (
                                    <ul className="max-h-48 divide-y overflow-y-auto rounded-md border text-[12px]">
                                        {selected.usageRows.map((usage) => (
                                            <li
                                                key={`${usage.type}-${usage.name}`}
                                                className="flex items-center gap-2 px-3 py-1"
                                            >
                                                <span className="text-muted-foreground w-20 shrink-0 text-[11px]">
                                                    {usage.type}
                                                </span>
                                                {usage.url ? (
                                                    <a href={usage.url} className="truncate underline">
                                                        {usage.name}
                                                    </a>
                                                ) : (
                                                    <span className="truncate">{usage.name}</span>
                                                )}
                                            </li>
                                        ))}
                                    </ul>
                                )}
                            </div>

                            <DialogFooter className="flex-wrap items-center justify-between">
                                <div>
                                    {selected.canDelete && !selected.isInUse ? (
                                        <Button
                                            type="button"
                                            variant="destructive"
                                            onClick={() => {
                                                setSelectedUuid(null);
                                                setDeleting(selected);
                                            }}
                                        >
                                            Delete
                                        </Button>
                                    ) : null}
                                </div>
                                <div className="flex items-center gap-2">
                                    {selected.canUpdate ? (
                                        <Button
                                            type="button"
                                            variant="outline"
                                            disabled={!selected.rotation.hasServers && !selected.rotation.running}
                                            onClick={() => {
                                                setKeyType('ed25519');
                                                setRotating(selected);
                                            }}
                                        >
                                            {selected.rotation.hasServers || selected.rotation.running
                                                ? 'Rotate key'
                                                : 'Rotation result'}
                                        </Button>
                                    ) : null}
                                    <Button type="submit" disabled={updateForm.processing || !selected.canUpdate}>
                                        Save changes
                                    </Button>
                                </div>
                            </DialogFooter>
                        </form>
                    ) : null}
                </DialogContent>
            </Dialog>

            <Dialog open={cleaning} onOpenChange={setCleaning}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Confirm unused SSH Key Deletion?</DialogTitle>
                        <DialogDescription>
                            All unused SSH keys (marked with unused) are permanently deleted.
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setCleaning(false)}>
                            Cancel
                        </Button>
                        <Button variant="destructive" onClick={cleanup}>
                            Delete unused keys
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog open={deleting !== null} onOpenChange={(open) => !open && setDeleting(null)}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Confirm Private Key Deletion?</DialogTitle>
                        <DialogDescription>
                            This private key will be permanently deleted. Coolify does not remove its public key from
                            servers. To remove it, rotate the key before you delete it.
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setDeleting(null)}>
                            Cancel
                        </Button>
                        <Button variant="destructive" onClick={remove}>
                            Delete private key
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog open={rotating !== null} onOpenChange={(open) => !open && setRotating(null)}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Rotate key</DialogTitle>
                        <DialogDescription>
                            Move the servers to a new key. Servers that fail stay on this key.
                        </DialogDescription>
                    </DialogHeader>
                    {rotating ? (
                        <div className="flex flex-col gap-3 text-[12px]">
                            <ul className="divide-y rounded-md border">
                                {rotating.rotation.rows.map((row) => (
                                    <li key={row.name} className="flex flex-col gap-0.5 px-3 py-2">
                                        <div className="flex items-center gap-2">
                                            <span>{row.name}</span>
                                            <span className="ml-auto">
                                                <RotationBadge row={row} running={rotating.rotation.running} />
                                            </span>
                                        </div>
                                        {row.message ? (
                                            <span className="text-muted-foreground text-[11px]">{row.message}</span>
                                        ) : null}
                                    </li>
                                ))}
                            </ul>
                            {rotating.rotation.error ? (
                                <p className="text-destructive-foreground text-[11px]">{rotating.rotation.error}</p>
                            ) : null}
                            {rotating.rotation.newKeyName ? (
                                <p className="text-muted-foreground text-[11px]">
                                    New key: <span className="font-medium">{rotating.rotation.newKeyName}</span>
                                </p>
                            ) : null}
                            {rotating.rotation.usedByOthers ? (
                                <p className="text-muted-foreground text-[11px]">
                                    Applications and Git sources stay on this key.
                                </p>
                            ) : null}
                            {!rotating.rotation.running && !rotating.rotation.hasServers ? (
                                <p className="text-muted-foreground text-[11px]">
                                    Nothing uses this key now. You can delete it.
                                </p>
                            ) : null}
                            {!rotating.rotation.running &&
                            !rotating.rotation.newKeyName &&
                            rotating.rotation.hasServers ? (
                                <div className="grid gap-1.5">
                                    <Label htmlFor="u17-key-type">New key type</Label>
                                    <select
                                        id="u17-key-type"
                                        value={keyType}
                                        onChange={(event) => setKeyType(event.target.value)}
                                        className="border-input h-9 rounded-md border bg-transparent px-3 text-sm"
                                    >
                                        {keyTypes.map((option) => (
                                            <option key={option.value} value={option.value}>
                                                {option.label}
                                            </option>
                                        ))}
                                    </select>
                                </div>
                            ) : null}
                        </div>
                    ) : null}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setRotating(null)}>
                            Close
                        </Button>
                        {rotating?.rotation.hasServers || rotating?.rotation.running ? (
                            <Button disabled={rotating?.rotation.running} onClick={rotate}>
                                {rotating?.rotation.running ? 'Rotating...' : 'Rotate key'}
                            </Button>
                        ) : null}
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </AppShell>
    );
}

function SecretField({
    keyUuid,
    canUpdate,
    newPrivateKey,
    onChangeNewPrivateKey,
    error: formError,
}: {
    keyUuid: string;
    canUpdate: boolean;
    newPrivateKey: string;
    onChangeNewPrivateKey: (value: string) => void;
    error?: string;
}) {
    const [state, setState] = useState<'hidden' | 'password' | 'revealed' | 'replacing'>('hidden');
    const [password, setPassword] = useState('');
    const [revealed, setRevealed] = useState('');
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);

    const reveal = async () => {
        setBusy(true);
        setError('');
        try {
            const response = await postJSON(`/security/private-key/${keyUuid}/reveal`, { password });
            const body = (await response.json()) as { value?: string; error?: string };
            if (!response.ok) {
                setError(body.error ?? 'The private key could not be revealed.');

                return;
            }
            setRevealed(body.value ?? '');
            setState('revealed');
            setPassword('');
        } catch {
            setError('The private key could not be revealed.');
        } finally {
            setBusy(false);
        }
    };

    return (
        <div className="grid gap-2 border-t pt-3">
            <div className="flex items-center justify-between gap-3">
                <Label>Private key</Label>
                {canUpdate ? (
                    <div className="flex items-center gap-3 text-[11px] font-medium">
                        <button
                            type="button"
                            className="text-primary hover:underline"
                            onClick={() => {
                                setError('');
                                if (state === 'revealed' || state === 'password') {
                                    setState('hidden');
                                    setRevealed('');
                                } else {
                                    setState('password');
                                }
                            }}
                        >
                            {state === 'revealed' || state === 'password' ? 'Hide key' : 'Reveal key'}
                        </button>
                        <button
                            type="button"
                            className="text-primary hover:underline"
                            onClick={() => {
                                setError('');
                                setRevealed('');
                                setState(state === 'replacing' ? 'hidden' : 'replacing');
                            }}
                        >
                            {state === 'replacing' ? 'Cancel replace' : 'Replace key'}
                        </button>
                    </div>
                ) : null}
            </div>
            {state === 'hidden' ? (
                <p className="text-muted-foreground text-[11px]">
                    The private key is stored encrypted and is not shown. Use the public key and the fingerprint to
                    identify it.
                </p>
            ) : null}
            {state === 'password' ? (
                <div className="flex items-end gap-2">
                    <div className="flex-1">
                        <Label htmlFor={`u17-reveal-${keyUuid}`}>Enter your password to reveal the private key</Label>
                        <Input
                            id={`u17-reveal-${keyUuid}`}
                            type="password"
                            value={password}
                            placeholder="Enter your password"
                            onChange={(event) => setPassword(event.target.value)}
                            onKeyDown={(event) => {
                                if (event.key === 'Enter') {
                                    event.preventDefault();
                                    void reveal();
                                }
                            }}
                        />
                    </div>
                    <Button type="button" disabled={!password || busy} onClick={() => void reveal()}>
                        Reveal
                    </Button>
                </div>
            ) : null}
            {state === 'revealed' ? (
                <pre className="bg-muted overflow-x-auto rounded-md p-2 font-mono text-xs whitespace-pre">
                    {revealed}
                </pre>
            ) : null}
            {state === 'replacing' ? (
                <textarea
                    id={`u17-new-key-${keyUuid}`}
                    rows={8}
                    value={newPrivateKey}
                    onChange={(event) => onChangeNewPrivateKey(event.target.value)}
                    placeholder="Paste the new private key. Leave empty to keep the stored key."
                    className="border-input rounded-md border bg-transparent p-2 font-mono text-xs"
                />
            ) : null}
            {formError ? <p className="text-destructive-foreground text-[11px]">{formError}</p> : null}
            {error ? <p className="text-destructive-foreground text-[11px]">{error}</p> : null}
        </div>
    );
}

function RotationBadge({ row, running }: { row: RotationServer; running: boolean }) {
    if (row.status === 'moved' || row.status === 'moved_old_pending') {
        return <Badge className="bg-green-600">Moved</Badge>;
    }
    if (row.status === 'moved_old_not_removed') {
        return <Badge variant="outline">Moved</Badge>;
    }
    if (row.status === 'failed' || row.status === 'old_key_not_found' || row.status === 'unreachable') {
        return <Badge variant="destructive">Failed</Badge>;
    }
    if (row.status === 'skipped' || row.transferred) {
        return <Badge variant="outline">Transferred</Badge>;
    }
    if (running) {
        return <Badge variant="outline">Waiting</Badge>;
    }
    if (!row.reachable) {
        return <Badge variant="outline">Not reachable</Badge>;
    }

    return null;
}

async function postJSON(url: string, body: unknown): Promise<Response> {
    const cookie = document.cookie
        .split('; ')
        .find((item) => item.startsWith('XSRF-TOKEN='))
        ?.slice('XSRF-TOKEN='.length);

    return fetch(url, {
        method: 'POST',
        headers: {
            'Content-Type': 'application/json',
            Accept: 'application/json',
            'X-XSRF-TOKEN': cookie ? decodeURIComponent(cookie) : '',
        },
        body: JSON.stringify(body),
    });
}
