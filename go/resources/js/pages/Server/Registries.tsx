import { router, useForm } from '@inertiajs/react';
import { Container, RefreshCw } from 'lucide-react';
import { useState } from 'react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U15ServerShell from '@/components/server/U15ServerShell';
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
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

export interface RegistryProvider {
    value: string;
    label: string;
    registry: string;
    username: string;
    placeholder: string;
    hint: string;
}

interface RegistryUser {
    type: string;
    name: string;
    link: string | null;
}

interface RegistryRow {
    registry: string;
    logged_in: boolean;
    source: string | null;
    username: string | null;
    used_by: RegistryUser[] | null;
}

interface RegistriesProps {
    shell: Shell;
    server: ServerSummary;
    registries: RegistryRow[] | null;
    error: string;
    providers: RegistryProvider[];
    canManage: boolean;
    functional: boolean;
}

export function RegistryLoginDialog({
    open,
    onOpenChange,
    action,
    providers,
    registry,
    username,
}: {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    action: string;
    providers: RegistryProvider[];
    registry?: string;
    username?: string;
}) {
    const [provider, setProvider] = useState(providers.find((item) => item.registry === registry)?.value ?? 'custom');
    const selected = providers.find((item) => item.value === provider) ?? providers[providers.length - 1];
    const form = useForm({
        provider,
        registry: registry ?? selected.registry,
        username: username ?? selected.username,
        password: '',
    });

    const chooseProvider = (value: string) => {
        setProvider(value);
        const preset = providers.find((item) => item.value === value);
        form.setData({
            provider: value,
            registry: registry ?? preset?.registry ?? '',
            username: username || preset?.username || '',
            password: '',
        });
    };

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{registry ? `Edit login for ${registry}` : 'Log in to a registry'}</DialogTitle>
                    <DialogDescription>
                        Coolify does not save the token. Docker saves the login on the server in ~/.docker/config.json,
                        encoded but not encrypted.
                    </DialogDescription>
                </DialogHeader>
                <form
                    className="flex flex-col gap-3"
                    onSubmit={(event) => {
                        event.preventDefault();
                        form.post(action, {
                            preserveScroll: true,
                            onSuccess: () => {
                                form.reset('password');
                                onOpenChange(false);
                            },
                        });
                    }}
                >
                    {registry ? null : (
                        <div className="flex flex-col gap-2">
                            <Label>Provider</Label>
                            <Select value={provider} onValueChange={(value) => chooseProvider(String(value))}>
                                <SelectTrigger>
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                    {providers.map((item) => (
                                        <SelectItem key={item.value} value={item.value}>
                                            {item.label}
                                        </SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                        </div>
                    )}
                    {selected.hint ? <p className="text-muted-foreground text-[12px]">{selected.hint}</p> : null}
                    <div className="grid gap-3 sm:grid-cols-2">
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="registry">Registry</Label>
                            <Input
                                id="registry"
                                value={form.data.registry}
                                onChange={(event) => form.setData('registry', event.target.value)}
                                placeholder={selected.placeholder}
                                readOnly={Boolean(registry) || selected.registry !== ''}
                            />
                            {form.errors.registry ? (
                                <p className="text-error text-[11px]">{form.errors.registry}</p>
                            ) : null}
                        </div>
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="username">Username</Label>
                            <Input
                                id="username"
                                value={form.data.username}
                                onChange={(event) => form.setData('username', event.target.value)}
                            />
                            {form.errors.username ? (
                                <p className="text-error text-[11px]">{form.errors.username}</p>
                            ) : null}
                        </div>
                    </div>
                    <div className="flex flex-col gap-2">
                        <Label htmlFor="password">
                            {provider === 'google' ? 'Service account JSON key' : 'Password or token'}
                        </Label>
                        <Input
                            id="password"
                            type={provider === 'google' ? 'text' : 'password'}
                            value={form.data.password}
                            onChange={(event) => form.setData('password', event.target.value)}
                        />
                        {form.errors.password ? <p className="text-error text-[11px]">{form.errors.password}</p> : null}
                    </div>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                            Cancel
                        </Button>
                        <Button type="submit" disabled={form.processing}>
                            {registry ? 'Update login' : 'Log in'}
                        </Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}

export function registryUsersSummary(row: RegistryRow): string {
    const users = row.used_by ?? [];
    if (users.length === 0) {
        return '-';
    }
    const counts = new Map<string, number>();
    for (const user of users) {
        counts.set(user.type, (counts.get(user.type) ?? 0) + 1);
    }

    return [...counts.entries()]
        .map(([type, count]) => `${count} ${type.toLowerCase()}${count === 1 ? '' : 's'}`)
        .join(' · ');
}

export function RegistryRowStatus({ row, error }: { row: RegistryRow; error: string }) {
    if (row.logged_in) {
        return (
            <span className="inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px] font-medium">
                <span className="bg-success size-1.5 rounded-full" />
                {row.source === 'credHelpers' ? 'Credential helper' : 'Logged in'}
            </span>
        );
    }
    if (error) {
        return <span className="text-muted-foreground text-[11px]">Unknown</span>;
    }

    return (
        <span className="border-warning/30 bg-warning/5 text-warning inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px] font-medium">
            <span className="bg-warning size-1.5 rounded-full" />
            Not logged in
        </span>
    );
}

export default function ServerRegistries({
    shell,
    server,
    registries,
    error,
    providers,
    canManage,
    functional,
}: RegistriesProps) {
    const [adding, setAdding] = useState(false);
    const rows = (registries ?? []).filter(
        (row) => !(row.registry === 'docker.io' && !row.logged_in && (row.used_by ?? []).length === 0),
    );
    const base = `/server/${server.uuid}/registries`;

    return (
        <U15ServerShell shell={shell} server={server} active="registries">
            <SettingsSection
                title="Registries"
                description="Registry logins read from the Docker config that deployments use."
                actions={
                    canManage ? (
                        <div className="flex items-center gap-2">
                            <Button size="sm" variant="outline" onClick={() => router.reload({ only: [] })}>
                                <RefreshCw aria-hidden="true" className="size-3.5" /> Refresh
                            </Button>
                            <Button size="sm" disabled={!functional} onClick={() => setAdding(true)}>
                                New
                            </Button>
                        </div>
                    ) : null
                }
            >
                {error ? <p className="text-error text-[12px]">{error}</p> : null}
                {rows.length === 0 ? (
                    <p className="text-muted-foreground text-[12px]">
                        Not logged in to any registry, and no resource on this server uses a private registry host.
                    </p>
                ) : (
                    <div className="overflow-x-auto">
                        <div className="text-muted-foreground grid min-w-[640px] grid-cols-[minmax(0,1fr)_9rem_minmax(0,1fr)_9rem] gap-3 border-b px-1 py-2 text-[11px] font-medium">
                            <span>Registry</span>
                            <span>Status</span>
                            <span>Used by</span>
                            <span className="text-right">Actions</span>
                        </div>
                        {rows.map((row) => (
                            <div
                                key={row.registry}
                                className="grid min-w-[640px] grid-cols-[minmax(0,1fr)_9rem_minmax(0,1fr)_9rem] items-center gap-3 border-b px-1 py-2 text-[12px] last:border-b-0"
                            >
                                <span className="truncate font-mono">{row.registry}</span>
                                <span>
                                    <RegistryRowStatus row={row} error={error} />
                                </span>
                                <span className="text-muted-foreground min-w-0 truncate">
                                    {registryUsersSummary(row)}
                                </span>
                                <span className="flex justify-end gap-1">
                                    {canManage && row.logged_in ? (
                                        <>
                                            <Button
                                                size="sm"
                                                variant="ghost"
                                                onClick={() =>
                                                    router.post(
                                                        `${base}/test`,
                                                        { registry: row.registry },
                                                        { preserveScroll: true },
                                                    )
                                                }
                                            >
                                                Test
                                            </Button>
                                            <Button
                                                size="sm"
                                                variant="ghost"
                                                onClick={() =>
                                                    router.post(
                                                        `${base}/logout`,
                                                        { registry: row.registry },
                                                        { preserveScroll: true },
                                                    )
                                                }
                                            >
                                                Delete
                                            </Button>
                                        </>
                                    ) : canManage && functional ? (
                                        <Button size="sm" variant="ghost" onClick={() => setAdding(true)}>
                                            Log in
                                        </Button>
                                    ) : null}
                                </span>
                            </div>
                        ))}
                    </div>
                )}
                <p className="text-muted-foreground mt-3 flex items-center gap-1.5 text-[12px]">
                    <Container aria-hidden="true" className="size-3.5" />
                    Use Log in, or run docker login &lt;registry&gt; on the server.
                </p>
            </SettingsSection>

            <RegistryLoginDialog
                open={adding}
                onOpenChange={setAdding}
                action={`${base}/login`}
                providers={providers}
            />
        </U15ServerShell>
    );
}
