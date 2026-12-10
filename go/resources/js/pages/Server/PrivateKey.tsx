import { Form, router } from '@inertiajs/react';
import { ChevronDown, Copy, KeyRound, Plus } from 'lucide-react';
import { useState } from 'react';
import { toast } from '@ui-sdk/react/toast';

import type { Shell } from '@/components/app-shell/types';
import { AddPrivateKeyDialog } from '@/components/server/AddPrivateKeyDialog';
import ServerShell, { SettingsSection } from '@/components/server/ServerShell';
import type { PrivateKeyOption, ServerSummary } from '@/components/server/types';
import { Button } from '@/components/ui/button';

interface PrivateKeyProps {
    shell: Shell;
    server: ServerSummary;
    privateKeys: PrivateKeyOption[];
    canManage: boolean;
    canCreateKey: boolean;
}

export default function ServerPrivateKey({
    shell,
    server,
    privateKeys,
    canManage,
    canCreateKey,
}: PrivateKeyProps) {
    const [menuOpen, setMenuOpen] = useState(false);
    const [manualOpen, setManualOpen] = useState(false);

    const copy = async (publicKey: string) => {
        try {
            await navigator.clipboard.writeText(publicKey);
            toast.success('Public key copied to clipboard.');
        } catch {
            toast.error('Failed to copy public key to clipboard.');
        }
    };

    const generate = (kind: 'ed25519' | 'rsa') => {
        setMenuOpen(false);
        router.post('/servers/keys/generate', { type: kind }, { preserveScroll: true });
    };

    return (
        <ServerShell shell={shell} server={server} active="private-key">
            <SettingsSection
                title="Private key"
                description="Choose the SSH key Coolify uses to connect to this server."
                actions={
                    <div className="flex items-center gap-2">
                        {canManage ? (
                            <Form action={`/server/${server.uuid}/private-key/check`} method="post">
                                {({ processing }) => (
                                    <Button type="submit" variant="outline" disabled={processing}>
                                        Check connection
                                    </Button>
                                )}
                            </Form>
                        ) : null}
                        {canCreateKey ? (
                            <div className="relative">
                                <Button
                                    type="button"
                                    onClick={() => setMenuOpen((open) => !open)}
                                    aria-haspopup="menu"
                                    aria-expanded={menuOpen}
                                >
                                    <Plus aria-hidden="true" className="size-3.5" />
                                    Add
                                    <ChevronDown aria-hidden="true" className="size-3 opacity-55" />
                                </Button>
                                {menuOpen ? (
                                    <div
                                        role="menu"
                                        className="bg-popover text-popover-foreground absolute right-0 z-50 mt-1 w-52 rounded-lg border p-1 shadow-md"
                                    >
                                        <button
                                            type="button"
                                            role="menuitem"
                                            className="hover:bg-accent flex w-full items-center gap-2.5 rounded-md px-2 py-1.5 text-left text-[13px]"
                                            onClick={() => generate('ed25519')}
                                        >
                                            Generate ED25519
                                        </button>
                                        <button
                                            type="button"
                                            role="menuitem"
                                            className="hover:bg-accent flex w-full items-center gap-2.5 rounded-md px-2 py-1.5 text-left text-[13px]"
                                            onClick={() => generate('rsa')}
                                        >
                                            Generate RSA
                                        </button>
                                        <button
                                            type="button"
                                            role="menuitem"
                                            className="hover:bg-accent flex w-full items-center gap-2.5 rounded-md px-2 py-1.5 text-left text-[13px]"
                                            onClick={() => {
                                                setMenuOpen(false);
                                                setManualOpen(true);
                                            }}
                                        >
                                            Add manually
                                        </button>
                                    </div>
                                ) : null}
                            </div>
                        ) : null}
                    </div>
                }
            >
                {privateKeys.length === 0 ? (
                    <div className="flex min-h-28 flex-col items-center justify-center rounded-lg border border-dashed p-4 text-center">
                        <KeyRound aria-hidden="true" className="text-muted-foreground/60 size-5" />
                        <p className="mt-2 text-[13px] font-medium">No private keys</p>
                        <p className="text-muted-foreground mt-1 text-[12px]">
                            Add or generate a private key to connect to this server.
                        </p>
                    </div>
                ) : (
                    <ul className="flex flex-col">
                        {privateKeys.map((key) => (
                            <li
                                key={key.id}
                                className="flex flex-col gap-3 border-b py-4 first:pt-0 last:border-b-0 last:pb-0 sm:flex-row sm:items-center sm:justify-between"
                            >
                                <div className="flex min-w-0 items-start gap-3">
                                    <span className="bg-muted text-muted-foreground flex size-9 shrink-0 items-center justify-center rounded-lg">
                                        <KeyRound aria-hidden="true" className="size-4" />
                                    </span>
                                    <div className="min-w-0 self-center">
                                        <div className="flex flex-wrap items-center gap-2">
                                            <p className="truncate text-[13px] font-medium">{key.name}</p>
                                            {key.isActive ? (
                                                <span className="bg-success/10 text-success inline-flex items-center rounded-full px-2 py-0.5 text-[11px] font-medium">
                                                    Active
                                                </span>
                                            ) : null}
                                        </div>
                                        {key.description ? (
                                            <p className="text-muted-foreground mt-1 text-[11px]">{key.description}</p>
                                        ) : null}
                                    </div>
                                </div>
                                <div className="flex shrink-0 items-center gap-2">
                                    <Button type="button" variant="outline" onClick={() => void copy(key.publicKey)}>
                                        <Copy aria-hidden="true" className="size-3.5" />
                                        Copy public key
                                    </Button>
                                    {!key.isActive && canManage && !server.isTransferred ? (
                                        <Form action={`/server/${server.uuid}/private-key`} method="post">
                                            {({ processing }) => (
                                                <>
                                                    <input type="hidden" name="private_key_id" value={key.id} />
                                                    <Button type="submit" disabled={processing}>
                                                        Use this key
                                                    </Button>
                                                </>
                                            )}
                                        </Form>
                                    ) : null}
                                </div>
                            </li>
                        ))}
                    </ul>
                )}
            </SettingsSection>

            <AddPrivateKeyDialog open={manualOpen} onOpenChange={setManualOpen} />
        </ServerShell>
    );
}
