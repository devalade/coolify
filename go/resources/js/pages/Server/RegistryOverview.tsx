import { Link, useForm } from '@inertiajs/react';
import { RefreshCw } from 'lucide-react';
import { useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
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

import { type RegistryProvider, RegistryRowStatus, registryUsersSummary } from './Registries';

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

interface OverviewServer {
    uuid: string;
    name: string;
    registries: RegistryRow[] | null;
    error: string;
}

interface OverviewProps {
    shell: Shell;
    servers: OverviewServer[];
    providers: RegistryProvider[];
}

export default function RegistryOverview({ shell, servers, providers }: OverviewProps) {
    const [open, setOpen] = useState(false);
    const [selected, setSelected] = useState<string[]>([]);
    const [provider, setProvider] = useState('dockerhub');
    const preset = providers.find((item) => item.value === provider) ?? providers[0];
    const form = useForm({
        servers: [] as string[],
        provider,
        registry: preset.registry,
        username: '',
        password: '',
    });

    const chooseProvider = (value: string) => {
        setProvider(value);
        const next = providers.find((item) => item.value === value);
        form.setData({
            servers: selected,
            provider: value,
            registry: next?.registry ?? '',
            username: next?.username ?? '',
            password: '',
        });
    };

    const toggleServer = (uuid: string) => {
        setSelected((current) =>
            current.includes(uuid) ? current.filter((item) => item !== uuid) : [...current, uuid],
        );
    };

    return (
        <AppShell shell={shell} title="Docker Registries">
            <div className="flex flex-col gap-5">
                <div className="flex flex-wrap items-start justify-between gap-3">
                    <div>
                        <h1 className="text-[24px] leading-7 font-semibold tracking-tight">Docker Registries</h1>
                        <p className="text-muted-foreground mt-1 max-w-2xl text-[12px]">
                            Registry logins on each server, read from the Docker config that deployments use. Use
                            Multi-server login, or run docker login &lt;registry&gt; on a server.
                        </p>
                    </div>
                    {servers.length > 0 ? <Button onClick={() => setOpen(true)}>Multi-server login</Button> : null}
                </div>

                {servers.length === 0 ? (
                    <div className="bg-card rounded-xl border px-4 py-8 text-center">
                        <p className="text-[13px] font-medium">No servers yet</p>
                        <p className="text-muted-foreground mt-1 text-[12px]">
                            Add a server to manage its Docker registry logins.
                        </p>
                    </div>
                ) : (
                    servers.map((server) => (
                        <section key={server.uuid} className="bg-card overflow-hidden rounded-xl border shadow-sm">
                            <header className="bg-muted/40 flex items-center gap-3 border-b px-4 py-2.5">
                                <Link
                                    href={`/server/${server.uuid}`}
                                    className="min-w-0 truncate text-[13px] font-semibold hover:underline"
                                >
                                    {server.name}
                                </Link>
                                <Button
                                    size="sm"
                                    variant="outline"
                                    className="ml-auto"
                                    onClick={() => window.location.reload()}
                                >
                                    <RefreshCw aria-hidden="true" className="size-3.5" /> Refresh
                                </Button>
                            </header>
                            {server.error ? <p className="text-error px-4 py-3 text-[12px]">{server.error}</p> : null}
                            {(() => {
                                const rows = (server.registries ?? []).filter(
                                    (row) =>
                                        !(
                                            row.registry === 'docker.io' &&
                                            !row.logged_in &&
                                            (row.used_by ?? []).length === 0
                                        ),
                                );
                                if (rows.length === 0) {
                                    return (
                                        <p className="text-muted-foreground px-4 py-3 text-[12px]">
                                            Not logged in to any registry, and no resource uses a private registry host.
                                        </p>
                                    );
                                }

                                return (
                                    <div className="overflow-x-auto">
                                        <div className="text-muted-foreground grid min-w-[560px] grid-cols-[minmax(0,1fr)_9rem_minmax(0,1fr)] gap-3 border-b px-4 py-2 text-[11px] font-medium">
                                            <span>Registry</span>
                                            <span>Status</span>
                                            <span>Used by</span>
                                        </div>
                                        {rows.map((row) => (
                                            <div
                                                key={row.registry}
                                                className="grid min-w-[560px] grid-cols-[minmax(0,1fr)_9rem_minmax(0,1fr)] items-center gap-3 border-b px-4 py-2 text-[12px] last:border-b-0"
                                            >
                                                <span className="truncate font-mono">{row.registry}</span>
                                                <span>
                                                    <RegistryRowStatus row={row} error={server.error} />
                                                </span>
                                                <span className="text-muted-foreground min-w-0 truncate">
                                                    {registryUsersSummary(row)}
                                                </span>
                                            </div>
                                        ))}
                                    </div>
                                );
                            })()}
                        </section>
                    ))
                )}
            </div>

            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Log in on multiple servers</DialogTitle>
                        <DialogDescription>Runs docker login on each server that you choose.</DialogDescription>
                    </DialogHeader>
                    <form
                        className="flex flex-col gap-3"
                        onSubmit={(event) => {
                            event.preventDefault();
                            form.transform(() => ({ ...form.data, servers: selected }));
                            form.post('/registries/login', {
                                onSuccess: () => {
                                    setOpen(false);
                                    form.reset('password');
                                },
                            });
                        }}
                    >
                        <div className="flex flex-col gap-2">
                            <Label>Servers</Label>
                            <div className="flex max-h-40 flex-col gap-2 overflow-auto rounded-lg border p-2">
                                {servers.map((server) => (
                                    <label key={server.uuid} className="flex items-center gap-2 text-[12px]">
                                        <Checkbox
                                            checked={selected.includes(server.uuid)}
                                            onCheckedChange={() => toggleServer(server.uuid)}
                                        />
                                        {server.name}
                                    </label>
                                ))}
                            </div>
                            {form.errors.servers ? (
                                <p className="text-error text-[11px]">{form.errors.servers}</p>
                            ) : null}
                        </div>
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
                        <div className="grid gap-3 sm:grid-cols-2">
                            <div className="flex flex-col gap-2">
                                <Label htmlFor="multi-registry">Registry</Label>
                                <Input
                                    id="multi-registry"
                                    value={form.data.registry}
                                    onChange={(event) => form.setData('registry', event.target.value)}
                                    placeholder={preset.placeholder}
                                    readOnly={preset.registry !== ''}
                                />
                                {form.errors.registry ? (
                                    <p className="text-error text-[11px]">{form.errors.registry}</p>
                                ) : null}
                            </div>
                            <div className="flex flex-col gap-2">
                                <Label htmlFor="multi-username">Username</Label>
                                <Input
                                    id="multi-username"
                                    value={form.data.username}
                                    onChange={(event) => form.setData('username', event.target.value)}
                                />
                            </div>
                        </div>
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="multi-password">
                                {provider === 'google' ? 'Service account JSON key' : 'Password or token'}
                            </Label>
                            <Input
                                id="multi-password"
                                type="password"
                                value={form.data.password}
                                onChange={(event) => form.setData('password', event.target.value)}
                            />
                            {form.errors.password ? (
                                <p className="text-error text-[11px]">{form.errors.password}</p>
                            ) : null}
                        </div>
                        <DialogFooter>
                            <Button type="button" variant="outline" onClick={() => setOpen(false)}>
                                Cancel
                            </Button>
                            <Button type="submit" disabled={form.processing || selected.length === 0}>
                                Log in
                            </Button>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>
        </AppShell>
    );
}
