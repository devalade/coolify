import { Link, router, useForm } from '@inertiajs/react';
import { ChevronDown, Plus, Server as ServerIcon } from 'lucide-react';
import { useEffect, useRef, useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { AddPrivateKeyDialog } from '@/components/server/AddPrivateKeyDialog';
import type { PrivateKeyOption, RoleOption } from '@/components/server/types';
import { Button, buttonVariants } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { cn } from '@/lib/utils';

interface CreateProps {
    shell: Shell;
    type: string;
    defaultName: string;
    defaultUser: string;
    defaultPort: number;
    privateKeys: PrivateKeyOption[];
    selectedKeyId: number;
    canCreateKey: boolean;
    serverRoles: RoleOption[];
    selectedRole: string;
    scanImages: boolean;
    limitReached: boolean;
}

export default function ServerCreate({
    shell,
    type,
    defaultName,
    defaultUser,
    defaultPort,
    privateKeys,
    selectedKeyId,
    canCreateKey,
    serverRoles,
    selectedRole,
    scanImages,
    limitReached,
}: CreateProps) {
    const [pickedKey, setPickedKey] = useState<number | null>(null);
    const [selectedRoleValue, setSelectedRoleValue] = useState(selectedRole);
    const [advanced, setAdvanced] = useState(false);
    const [roleOpen, setRoleOpen] = useState(false);
    const [keyListOpen, setKeyListOpen] = useState(false);
    const [keyMenuOpen, setKeyMenuOpen] = useState(false);
    const [manualOpen, setManualOpen] = useState(false);
    const menuRef = useRef<HTMLDivElement>(null);

    const activeKeyId = pickedKey ?? selectedKeyId;
    const form = useForm({
        name: defaultName,
        description: '',
        ip: '',
        user: defaultUser,
        port: defaultPort,
        private_key_id: activeKeyId,
        server_role: selectedRoleValue,
        scan_images: scanImages ? 'on' : 'off',
    });

    useEffect(() => {
        const onPointerDown = (event: MouseEvent) => {
            if (menuRef.current && !menuRef.current.contains(event.target as Node)) {
                setKeyMenuOpen(false);
            }
        };
        window.addEventListener('mousedown', onPointerDown);

        return () => window.removeEventListener('mousedown', onPointerDown);
    }, []);

    useEffect(() => {
        if (pickedKey === null && selectedKeyId > 0) {
            form.setData('private_key_id', selectedKeyId);
        }
    }, [pickedKey, selectedKeyId]);

    const currentKey = privateKeys.find((key) => key.id === activeKeyId);
    const currentRole = serverRoles.find((role) => role.value === selectedRoleValue);

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.post('/servers');
    };

    const generate = (kind: 'ed25519' | 'rsa') => {
        setKeyMenuOpen(false);
        router.post('/servers/keys/generate', { type: kind }, { preserveScroll: true });
    };

    return (
        <AppShell shell={shell} title="New server">
            <div className="flex flex-col gap-5">
                <div className="flex flex-wrap items-center justify-between gap-3">
                    <h1 className="text-[24px] leading-7 font-semibold tracking-tight">New server</h1>
                    {type ? (
                        <Link href="/servers/new" className={buttonVariants({ variant: 'outline' })}>
                            Change method
                        </Link>
                    ) : null}
                </div>

                {!type ? (
                    <section className="bg-card rounded-xl border shadow-sm">
                        <div className="border-b px-4 py-3">
                            <h2 className="text-[13px] font-semibold">Add a server</h2>
                            <p className="text-muted-foreground mt-0.5 text-[11px]">
                                Connect a server you already manage.
                            </p>
                        </div>
                        <div className="grid grid-cols-1 gap-3 p-3 sm:grid-cols-2 lg:grid-cols-4">
                            <Link
                                href="/servers/new/manual"
                                className="bg-card group hover:border-foreground/20 flex min-h-32 flex-col rounded-xl border p-3 shadow-sm transition-all hover:-translate-y-px hover:shadow-md"
                            >
                                <span className="bg-muted text-muted-foreground flex size-8 items-center justify-center rounded-lg border">
                                    <ServerIcon aria-hidden="true" className="size-4" />
                                </span>
                                <div className="mt-auto pt-5">
                                    <h3 className="text-[13px] font-semibold">IP address or domain</h3>
                                    <p className="text-muted-foreground mt-1 text-[11px] leading-4">
                                        Connect an existing server over SSH.
                                    </p>
                                </div>
                            </Link>
                        </div>
                    </section>
                ) : (
                    <form onSubmit={submit} className="flex flex-col gap-6">
                        <section className="bg-card rounded-xl border shadow-sm">
                            <header className="flex flex-wrap items-start justify-between gap-3 border-b px-4 py-3">
                                <div className="min-w-0">
                                    <h2 className="text-[13px] font-semibold">Connect a server</h2>
                                    <p className="text-muted-foreground mt-0.5 text-[11px]">
                                        Add an existing Linux server using its SSH connection details.
                                    </p>
                                </div>
                                <Button type="submit" disabled={form.processing || limitReached}>
                                    Continue
                                </Button>
                            </header>

                            <div className="flex flex-col gap-5 px-4 py-4">
                                {limitReached ? (
                                    <p className="bg-warning/10 text-warning rounded-lg border border-warning/30 px-3 py-2 text-[12px]">
                                        You have reached the server limit for your subscription.
                                    </p>
                                ) : null}

                                <div className="flex flex-col gap-2">
                                    <Label htmlFor="server-ip">IP address or domain</Label>
                                    <Input
                                        id="server-ip"
                                        value={form.data.ip}
                                        onChange={(event) => form.setData('ip', event.target.value)}
                                        placeholder="For example 127.0.0.1 or server.example.com"
                                        required
                                    />
                                    {form.errors.ip ? <p className="text-destructive text-xs">{form.errors.ip}</p> : null}
                                </div>

                                <div className="flex items-end gap-3">
                                    <div className="relative min-w-0 flex-1">
                                        <p className="mb-1.5 text-[12px] font-medium">Private key</p>
                                        <button
                                            type="button"
                                            aria-label="Private key"
                                            onClick={() => {
                                                setKeyMenuOpen(false);
                                                setKeyListOpen((open) => !open);
                                            }}
                                            className="border-input bg-transparent flex h-9 w-full items-center justify-between gap-2 rounded-md border px-3 text-left text-[13px] shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]"
                                        >
                                            <span className="truncate">
                                                {currentKey ? currentKey.name : 'Select a private key'}
                                            </span>
                                            <ChevronDown aria-hidden="true" className="size-3.5 opacity-55" />
                                        </button>
                                        {keyListOpen ? (
                                            <div
                                                role="listbox"
                                                aria-label="Private keys"
                                                className="bg-popover text-popover-foreground absolute z-50 mt-1 max-h-64 w-full overflow-y-auto rounded-lg border p-1 shadow-md"
                                            >
                                                {privateKeys.length === 0 ? (
                                                    <p className="text-muted-foreground px-2 py-1.5 text-[12px]">
                                                        No private keys yet.
                                                    </p>
                                                ) : null}
                                                {privateKeys.map((key) => (
                                                    <button
                                                        key={key.id}
                                                        type="button"
                                                        role="option"
                                                        aria-selected={key.id === activeKeyId}
                                                        onClick={() => {
                                                            setPickedKey(key.id);
                                                            form.setData('private_key_id', key.id);
                                                            setKeyListOpen(false);
                                                        }}
                                                        className={cn(
                                                            'hover:bg-accent flex w-full items-center rounded-md px-2 py-1.5 text-left text-[13px]',
                                                            key.id === activeKeyId && 'bg-accent font-medium',
                                                        )}
                                                    >
                                                        <span className="truncate">{key.name}</span>
                                                    </button>
                                                ))}
                                            </div>
                                        ) : null}
                                        {form.errors.private_key_id ? (
                                            <p className="text-destructive mt-1 text-xs">{form.errors.private_key_id}</p>
                                        ) : null}
                                    </div>

                                    {canCreateKey ? (
                                        <div ref={menuRef} className="relative shrink-0">
                                            <Button
                                                type="button"
                                                onClick={() => {
                                                    setKeyListOpen(false);
                                                    setKeyMenuOpen((open) => !open);
                                                }}
                                                aria-haspopup="menu"
                                                aria-expanded={keyMenuOpen}
                                            >
                                                <Plus aria-hidden="true" className="size-3.5" />
                                                New key
                                                <ChevronDown aria-hidden="true" className="size-3 opacity-55" />
                                            </Button>
                                            {keyMenuOpen ? (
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
                                                            setKeyMenuOpen(false);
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

                                <div className="grid gap-4 border-t pt-4 lg:grid-cols-2">
                                    <div className="flex flex-col gap-2">
                                        <Label htmlFor="server-name">Name</Label>
                                        <Input
                                            id="server-name"
                                            value={form.data.name}
                                            onChange={(event) => form.setData('name', event.target.value)}
                                            required
                                        />
                                        {form.errors.name ? (
                                            <p className="text-destructive text-xs">{form.errors.name}</p>
                                        ) : null}
                                    </div>
                                    <div className="flex flex-col gap-2">
                                        <Label htmlFor="server-description">Description</Label>
                                        <Input
                                            id="server-description"
                                            value={form.data.description}
                                            onChange={(event) => form.setData('description', event.target.value)}
                                        />
                                        {form.errors.description ? (
                                            <p className="text-destructive text-xs">{form.errors.description}</p>
                                        ) : null}
                                    </div>
                                </div>

                                <div className="border-t pt-4">
                                    <button
                                        type="button"
                                        onClick={() => setAdvanced((open) => !open)}
                                        aria-expanded={advanced}
                                        className="text-muted-foreground hover:text-foreground flex items-center gap-1.5 text-[12px] font-medium"
                                    >
                                        <ChevronDown
                                            aria-hidden="true"
                                            className={cn('size-3.5 transition-transform', advanced && 'rotate-180')}
                                        />
                                        Advanced settings
                                    </button>
                                    {advanced ? (
                                        <div className="mt-4 flex flex-col gap-4">
                                            <div className="grid gap-4 lg:grid-cols-2">
                                                <div className="flex flex-col gap-2">
                                                    <Label htmlFor="server-user">User</Label>
                                                    <Input
                                                        id="server-user"
                                                        value={form.data.user}
                                                        onChange={(event) => form.setData('user', event.target.value)}
                                                        required
                                                    />
                                                    {form.errors.user ? (
                                                        <p className="text-destructive text-xs">{form.errors.user}</p>
                                                    ) : null}
                                                </div>
                                                <div className="flex flex-col gap-2">
                                                    <Label htmlFor="server-port">Port</Label>
                                                    <Input
                                                        id="server-port"
                                                        type="number"
                                                        value={String(form.data.port)}
                                                        onChange={(event) =>
                                                            form.setData('port', Number(event.target.value))
                                                        }
                                                        required
                                                    />
                                                    {form.errors.port ? (
                                                        <p className="text-destructive text-xs">{form.errors.port}</p>
                                                    ) : null}
                                                </div>
                                            </div>
                                            <div className="flex flex-col gap-2">
                                                <p className="text-[12px] font-medium">Server role</p>
                                                <button
                                                    type="button"
                                                    aria-label="Server role"
                                                    aria-expanded={roleOpen}
                                                    onClick={() => setRoleOpen((open) => !open)}
                                                    className="border-input bg-transparent flex h-9 w-full items-center justify-between gap-2 rounded-md border px-3 text-left text-[13px] shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]"
                                                >
                                                    <span className="truncate">{currentRole ? currentRole.label : 'Select a role'}</span>
                                                    <ChevronDown aria-hidden="true" className="size-3.5 opacity-55" />
                                                </button>
                                                {roleOpen ? (
                                                    <div
                                                        role="listbox"
                                                        aria-label="Server role"
                                                        className="bg-popover text-popover-foreground z-50 mt-1 flex flex-col overflow-hidden rounded-lg border p-1 shadow-md"
                                                    >
                                                        {serverRoles.map((role) => (
                                                            <button
                                                                key={role.value}
                                                                type="button"
                                                                role="option"
                                                                aria-selected={role.value === selectedRoleValue}
                                                                onClick={() => {
                                                                    setSelectedRoleValue(role.value);
                                                                    form.setData('server_role', role.value);
                                                                    setRoleOpen(false);
                                                                }}
                                                                className={cn(
                                                                    'hover:bg-accent flex flex-col items-start rounded-md px-2 py-1.5 text-left',
                                                                    role.value === selectedRoleValue && 'bg-accent',
                                                                )}
                                                            >
                                                                <span className="text-[13px] font-medium">{role.label}</span>
                                                                <span className="text-muted-foreground text-[11px]">
                                                                    {role.description}
                                                                </span>
                                                            </button>
                                                        ))}
                                                    </div>
                                                ) : null}
                                            </div>
                                        </div>
                                    ) : null}
                                </div>
                            </div>
                        </section>

                        <section className="bg-card rounded-xl border shadow-sm">
                            <div className="border-b px-4 py-3">
                                <h2 className="text-[13px] font-semibold">Image scanning</h2>
                                <p className="text-muted-foreground mt-0.5 text-[11px]">
                                    Scan the images on this server for known vulnerabilities. You can change this later
                                    in the security settings of the server.
                                </p>
                            </div>
                            <div className="px-4 py-4">
                                <Label htmlFor="server-scan-images">Scan images for vulnerabilities</Label>
                                <select
                                    id="server-scan-images"
                                    value={form.data.scan_images}
                                    onChange={(event) => form.setData('scan_images', event.target.value)}
                                    className="border-input dark:bg-input/30 mt-2 flex h-9 w-full max-w-xs rounded-md border bg-transparent px-3 text-[13px] shadow-xs outline-none"
                                >
                                    <option value="off">Off</option>
                                    <option value="on">On</option>
                                </select>
                            </div>
                        </section>
                    </form>
                )}

                <AddPrivateKeyDialog open={manualOpen} onOpenChange={setManualOpen} />
            </div>
        </AppShell>
    );
}
