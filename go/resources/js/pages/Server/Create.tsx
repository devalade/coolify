import { Link, useForm } from '@inertiajs/react';
import { ChevronDown, Server as ServerIcon } from 'lucide-react';
import { useEffect, useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { PrivateKeyPicker } from '@/components/server/cloud/PrivateKeyPicker';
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
    providers: { type: string; label: string; description: string }[];
}

function ProviderIcon({ type, label }: { type: string; label: string }) {
    if (type === 'digital-ocean') {
        return (
            <svg role="img" aria-label={label} viewBox="0 0 24 24" fill="#0080FF" className="size-8 shrink-0">
                <path d="M12.04 0C5.408-.02.005 5.37.005 11.992h4.638c0-4.923 4.882-8.731 10.064-6.855a6.95 6.95 0 014.147 4.148c1.889 5.177-1.924 10.055-6.84 10.064v-4.61H7.391v4.623h4.61V24c7.86 0 13.967-7.588 11.397-15.83-1.115-3.59-3.985-6.446-7.575-7.575A12.8 12.8 0 0012.039 0zM7.39 19.362H3.828v3.564H7.39zm-3.563 0v-2.978H.85v2.978z" />
            </svg>
        );
    }

    if (type === 'vultr') {
        return (
            <svg role="img" aria-label={label} viewBox="0 0 32 32" className="size-8 shrink-0">
                <rect width="32" height="32" rx="7" fill="#007BFC" />
                <path d="M7 9h5.2l3.8 8.4L19.8 9H25l-7.6 15h-2.8z" fill="white" />
            </svg>
        );
    }

    if (type === 'hostinger') {
        return (
            <svg role="img" aria-label={label} viewBox="0 0 26 30" fill="#673DE6" className="size-8 shrink-0">
                <path
                    fillRule="evenodd"
                    clipRule="evenodd"
                    d="M0.000249566 14.046V0.000497794L6.99464 3.78046V10.1086L16.2538 10.1132L23.3617 14.046H0.000249566ZM18.1472 8.95059V0L25.3302 3.68591V13.1797L18.1472 8.95059ZM18.1472 26.1177V19.8441L8.81663 19.8376C8.82534 19.8793 1.59081 15.8418 1.59081 15.8418L25.3302 15.9547V30L18.1472 26.1177ZM0 26.1177L0.000248849 16.9393L6.99464 21.0683V29.8033L0 26.1177Z"
                />
            </svg>
        );
    }

    return (
        <svg role="img" aria-label={label} viewBox="0 0 200 200" className="size-8 shrink-0">
            <rect width="200" height="200" fill="#D50C2D" rx="8" />
            <path d="M40 40 H60 V90 H140 V40 H160 V160 H140 V110 H60 V160 H40 Z" fill="white" />
        </svg>
    );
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
    providers,
}: CreateProps) {
    const [pickedKey, setPickedKey] = useState<number | null>(null);
    const [selectedRoleValue, setSelectedRoleValue] = useState(selectedRole);
    const [advanced, setAdvanced] = useState(false);
    const [roleOpen, setRoleOpen] = useState(false);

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
        if (pickedKey === null && selectedKeyId > 0) {
            form.setData('private_key_id', selectedKeyId);
        }
    }, [pickedKey, selectedKeyId]);

    const currentRole = serverRoles.find((role) => role.value === selectedRoleValue);

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.post('/servers');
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
                    <div className="flex flex-col gap-6">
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

                        {providers.length > 0 ? (
                            <section className="bg-card rounded-xl border shadow-sm">
                                <div className="border-b px-4 py-3">
                                    <h2 className="text-[13px] font-semibold">Provision a server</h2>
                                    <p className="text-muted-foreground mt-0.5 text-[11px]">
                                        Create a server with a cloud provider.
                                    </p>
                                </div>
                                <div className="grid grid-cols-1 gap-3 p-3 sm:grid-cols-2 lg:grid-cols-4">
                                    {providers.map((provider) => (
                                        <Link
                                            key={provider.type}
                                            href={`/servers/new/${provider.type}`}
                                            className="bg-card group hover:border-foreground/20 flex min-h-32 flex-col rounded-xl border p-3 shadow-sm transition-all hover:-translate-y-px hover:shadow-md"
                                        >
                                            <ProviderIcon type={provider.type} label={provider.label} />
                                            <div className="mt-auto pt-5">
                                                <h3 className="text-[13px] font-semibold">{provider.label}</h3>
                                                <p className="text-muted-foreground mt-1 text-[11px] leading-4">
                                                    {provider.description}
                                                </p>
                                            </div>
                                        </Link>
                                    ))}
                                </div>
                            </section>
                        ) : null}
                    </div>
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
                                    {form.errors.ip ? (
                                        <p className="text-destructive text-xs">{form.errors.ip}</p>
                                    ) : null}
                                </div>

                                <PrivateKeyPicker
                                    privateKeys={privateKeys}
                                    value={activeKeyId}
                                    onChange={(id) => {
                                        setPickedKey(id);
                                        form.setData('private_key_id', id);
                                    }}
                                    canCreateKey={canCreateKey}
                                    error={form.errors.private_key_id}
                                />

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
                                                    <span className="truncate">
                                                        {currentRole ? currentRole.label : 'Select a role'}
                                                    </span>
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
                                                                <span className="text-[13px] font-medium">
                                                                    {role.label}
                                                                </span>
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
            </div>
        </AppShell>
    );
}
