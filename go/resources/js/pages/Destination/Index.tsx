import { Link, useForm } from '@inertiajs/react';
import { Network, Plus } from 'lucide-react';
import { useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { SelectField, TextField } from '@/components/settings/fields';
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

interface DestinationRow {
    uuid: string;
    name: string;
    server: string;
    type: string;
}

interface ServerOption {
    uuid: string;
    name: string;
    isSwarm: boolean;
}

interface Props {
    shell: Shell;
    destinations: DestinationRow[];
    servers: ServerOption[];
    canCreate: boolean;
    newNetwork: string;
}

function kebab(value: string) {
    return value
        .replace(/([a-z0-9])([A-Z])/g, '$1-$2')
        .replace(/[^a-zA-Z0-9]+/g, '-')
        .replace(/^-+|-+$/g, '')
        .toLowerCase();
}

export default function DestinationIndex({ shell, destinations, servers, canCreate, newNetwork }: Props) {
    const [creating, setCreating] = useState(false);
    const [search, setSearch] = useState('');
    const first = servers[0];
    const form = useForm({
        serverUuid: first?.uuid ?? '',
        name: first ? kebab(`${first.name}-${newNetwork}`) : '',
        network: newNetwork,
    });

    const query = search.trim().toLowerCase();
    const rows = destinations.filter(
        (row) => query === '' || [row.name, row.server, row.type].some((value) => value.toLowerCase().includes(query)),
    );

    const serverName = (uuid: string) => servers.find((server) => server.uuid === uuid)?.name ?? '';
    const changeServer = (uuid: string) => {
        form.setData({ ...form.data, serverUuid: uuid, name: kebab(`${serverName(uuid)}-${form.data.network}`) });
    };
    const changeNetwork = (network: string) => {
        form.setData({ ...form.data, network, name: kebab(`${serverName(form.data.serverUuid)}-${network}`) });
    };
    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.post('/destinations', { preserveScroll: true });
    };

    return (
        <AppShell shell={shell} title="Destinations">
            <div className="flex flex-col gap-5">
                <header className="flex flex-wrap items-start justify-between gap-3">
                    <div>
                        <h1 className="text-2xl font-semibold tracking-tight">Destinations</h1>
                        <p className="text-muted-foreground mt-1 text-[13px]">
                            {destinations.length} {destinations.length === 1 ? 'network endpoint' : 'network endpoints'}
                        </p>
                    </div>
                    {canCreate ? (
                        <Button size="sm" onClick={() => setCreating(true)}>
                            <Plus aria-hidden="true" className="size-3.5" />
                            New destination
                        </Button>
                    ) : null}
                </header>

                {destinations.length === 0 ? (
                    <div className="bg-card rounded-xl border p-8 text-center">
                        <Network aria-hidden="true" className="text-muted-foreground mx-auto size-6" />
                        <h2 className="mt-3 text-[13px] font-semibold">No destinations yet</h2>
                        <p className="text-muted-foreground mx-auto mt-1 max-w-md text-[12px]">
                            Add a Docker network endpoint to choose where your resources are deployed.
                        </p>
                    </div>
                ) : (
                    <section className="bg-card rounded-xl border">
                        <div className="border-b p-3">
                            <Input
                                type="search"
                                aria-label="Search destinations"
                                placeholder="Search destinations"
                                className="max-w-sm"
                                value={search}
                                onChange={(event) => setSearch(event.target.value)}
                            />
                        </div>
                        {rows.length === 0 ? (
                            <p className="text-muted-foreground p-6 text-center text-[13px]">
                                No destinations match your search.
                            </p>
                        ) : (
                            <ul className="divide-y">
                                {rows.map((row) => (
                                    <li key={row.uuid}>
                                        <Link
                                            href={`/destination/${row.uuid}`}
                                            className="hover:bg-muted/50 grid min-h-14 grid-cols-[minmax(0,1fr)_auto] items-center gap-3 px-4 py-2.5 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_9rem]"
                                        >
                                            <span className="truncate text-[13px] font-semibold">{row.name}</span>
                                            <span className="text-muted-foreground hidden truncate text-[12px] sm:block">
                                                {row.server}
                                            </span>
                                            <Badge variant={row.type === 'Docker Swarm' ? 'outline' : 'secondary'}>
                                                {row.type}
                                            </Badge>
                                        </Link>
                                    </li>
                                ))}
                            </ul>
                        )}
                    </section>
                )}
            </div>

            <Dialog open={creating} onOpenChange={setCreating}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>New Destination</DialogTitle>
                        <DialogDescription>
                            A Docker network on one of your servers. Coolify creates the network when it does not exist.
                        </DialogDescription>
                    </DialogHeader>
                    <form onSubmit={submit} className="grid gap-4">
                        <SelectField
                            id="destination-server"
                            label="Server"
                            value={form.data.serverUuid}
                            error={form.errors.serverUuid}
                            options={servers.map((server) => ({
                                value: server.uuid,
                                label: server.isSwarm ? `${server.name} (Swarm)` : server.name,
                            }))}
                            onChange={changeServer}
                        />
                        <TextField
                            id="destination-network"
                            label="Network"
                            value={form.data.network}
                            error={form.errors.network}
                            helper="Letters, numbers, dots, hyphens, and underscores. Start with a letter or number."
                            onChange={changeNetwork}
                        />
                        <TextField
                            id="destination-name"
                            label="Name"
                            value={form.data.name}
                            error={form.errors.name}
                            onChange={(value) => form.setData('name', value)}
                        />
                        <DialogFooter>
                            <Button type="button" variant="outline" onClick={() => setCreating(false)}>
                                Cancel
                            </Button>
                            <Button type="submit" disabled={form.processing}>
                                Continue
                            </Button>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>
        </AppShell>
    );
}
