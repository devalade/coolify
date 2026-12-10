import { router } from '@inertiajs/react';
import { useState, type FormEvent } from 'react';

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

import ConfirmDialog from './ConfirmDialog';
import { passkeyDeviceName, registerPasskey } from './passkey-browser';
import { sectionClass, type ProfilePasskey, type ProfilePasskeys } from './types';

function when(value: string | null): string {
    return value === null ? '' : new Date(value).toLocaleDateString(undefined, { dateStyle: 'medium' });
}

function AddForm({ onDone }: { onDone: () => void }) {
    const [name, setName] = useState(passkeyDeviceName());
    const [loading, setLoading] = useState(false);
    const [error, setError] = useState('');

    const submit = async (event: FormEvent) => {
        event.preventDefault();
        setLoading(true);
        setError('');
        try {
            if (await registerPasskey(name.trim())) {
                router.post('/profile/passkeys/registered', {}, { preserveScroll: true, onFinish: onDone });

                return;
            }
        } catch (failure) {
            setError(failure instanceof Error ? failure.message : 'The passkey could not be created.');
        }
        setLoading(false);
    };

    return (
        <form onSubmit={(event) => void submit(event)} className="grid gap-2">
            <div className="flex items-end gap-2">
                <div className="grid flex-1 gap-1.5">
                    <Label htmlFor="u19-passkey-name">Passkey name</Label>
                    <Input
                        id="u19-passkey-name"
                        value={name}
                        maxLength={255}
                        onChange={(event) => setName(event.target.value)}
                    />
                </div>
                <Button type="submit" size="sm" disabled={loading || name.trim() === ''}>
                    Create passkey
                </Button>
                <Button type="button" variant="outline" size="sm" onClick={onDone}>
                    Cancel
                </Button>
            </div>
            {error ? <p className="text-destructive-foreground text-[11px]">{error}</p> : null}
        </form>
    );
}

function PasskeyRow({ passkey, onDelete }: { passkey: ProfilePasskey; onDelete: () => void }) {
    const [editing, setEditing] = useState(false);
    const [name, setName] = useState(passkey.name);
    const [error, setError] = useState('');

    const rename = (event: FormEvent) => {
        event.preventDefault();
        router.patch(
            `/profile/passkeys/${passkey.id}`,
            { name },
            {
                preserveScroll: true,
                onSuccess: () => setEditing(false),
                onError: (errors) => setError(errors.name ?? 'The passkey could not be renamed.'),
            },
        );
    };

    return (
        <li className="flex flex-wrap items-center justify-between gap-3 rounded-lg border p-3">
            <div className="min-w-0">
                {editing ? (
                    <form onSubmit={rename} className="flex items-center gap-2">
                        <Input
                            aria-label="Passkey name"
                            value={name}
                            maxLength={255}
                            onChange={(event) => setName(event.target.value)}
                        />
                        <Button type="submit" size="sm">
                            Save
                        </Button>
                    </form>
                ) : (
                    <p className="text-[13px] font-semibold">{passkey.name}</p>
                )}
                {error ? <p className="text-destructive-foreground text-[11px]">{error}</p> : null}
                <p className="text-muted-foreground mt-1 text-[11px]">
                    Passkey · Added {when(passkey.createdAt)} ·{' '}
                    {passkey.lastUsedAt ? `Last used ${when(passkey.lastUsedAt)}` : 'Not used yet'}
                </p>
            </div>
            <div className="flex items-center gap-2">
                <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => {
                        setEditing((value) => !value);
                        setName(passkey.name);
                        setError('');
                    }}
                >
                    {editing ? 'Cancel' : 'Rename'}
                </Button>
                <Button type="button" variant="destructive" size="sm" onClick={onDelete}>
                    Delete
                </Button>
            </div>
        </li>
    );
}

/** The passkeys card, shown when the instance turned passkeys on. */
export default function PasskeysSection({
    passkeys,
    asksPasswordForAdd,
    asksPasswordForDelete,
}: {
    passkeys: ProfilePasskeys;
    asksPasswordForAdd: boolean;
    asksPasswordForDelete: boolean;
}) {
    const [adding, setAdding] = useState(passkeys.addForm);
    const [starting, setStarting] = useState(false);
    const [deleting, setDeleting] = useState<ProfilePasskey | null>(null);
    const [processing, setProcessing] = useState(false);
    const [error, setError] = useState('');

    if (!passkeys.enabled) {
        return null;
    }

    const start = (password: string) => {
        setProcessing(true);
        setError('');
        router.post(
            '/profile/passkeys/start',
            { password },
            {
                preserveScroll: true,
                onSuccess: () => {
                    setStarting(false);
                    setAdding(true);
                },
                onError: (errors) => setError(errors.password ?? 'The password check failed.'),
                onFinish: () => setProcessing(false),
            },
        );
    };

    const destroy = (password: string) => {
        if (deleting === null) {
            return;
        }
        setProcessing(true);
        setError('');
        router.delete(`/profile/passkeys/${deleting.id}`, {
            data: { password },
            preserveScroll: true,
            onSuccess: () => setDeleting(null),
            onError: (errors) => setError(errors.password ?? 'The passkey could not be deleted.'),
            onFinish: () => setProcessing(false),
        });
    };

    return (
        <section className={sectionClass}>
            <header className="flex items-start justify-between gap-3 border-b px-4 py-3">
                <div>
                    <h2 className="text-[13px] font-semibold">Passkeys</h2>
                    <p className="text-muted-foreground max-w-2xl text-[11px]">
                        Sign in with your fingerprint, face, or a security key. A passkey sign-in skips two-factor
                        authentication.
                    </p>
                </div>
                {passkeys.available && !adding ? (
                    <Button
                        type="button"
                        size="sm"
                        onClick={() => {
                            setError('');
                            if (asksPasswordForAdd) {
                                setStarting(true);
                            } else {
                                start('');
                            }
                        }}
                    >
                        Add passkey
                    </Button>
                ) : null}
            </header>

            <div className="grid gap-3 p-4">
                {passkeys.available ? null : (
                    <Alert>
                        <AlertTitle>Passkeys are not available on this address</AlertTitle>
                        <AlertDescription>
                            Passkeys need HTTPS on the instance domain, or <code>localhost</code>. An IP address does
                            not work.
                        </AlertDescription>
                    </Alert>
                )}

                {passkeys.available && adding ? <AddForm onDone={() => setAdding(false)} /> : null}

                {passkeys.items.length > 0 ? (
                    <ul className="grid gap-2">
                        {passkeys.items.map((passkey) => (
                            <PasskeyRow
                                key={`${passkey.id}-${passkey.name}`}
                                passkey={passkey}
                                onDelete={() => {
                                    setError('');
                                    setDeleting(passkey);
                                }}
                            />
                        ))}
                    </ul>
                ) : passkeys.available && !adding ? (
                    <div className="text-muted-foreground text-[12px]">
                        <p className="text-foreground font-medium">No passkeys</p>
                        <p>Add a passkey to sign in without your password.</p>
                    </div>
                ) : null}
            </div>

            <ConfirmDialog
                open={starting}
                onOpenChange={setStarting}
                title="Add a passkey?"
                description="Confirm your password before you register a new passkey."
                asksPassword
                submitLabel="Continue"
                processing={processing}
                error={error}
                onSubmit={start}
            />
            {deleting ? (
                <ConfirmDialog
                    open
                    onOpenChange={(next) => {
                        if (!next) {
                            setDeleting(null);
                        }
                    }}
                    title="Delete passkey?"
                    actions={['You cannot sign in with this passkey after it is deleted.']}
                    asksPassword={asksPasswordForDelete}
                    confirmText={deleting.name}
                    confirmLabel="Enter the passkey name to confirm"
                    submitLabel="Delete passkey"
                    destructive
                    processing={processing}
                    error={error}
                    onSubmit={destroy}
                />
            ) : null}
        </section>
    );
}
