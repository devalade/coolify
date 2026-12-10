import { Link, router, useForm } from '@inertiajs/react';
import { Network, RefreshCw } from 'lucide-react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U15ServerShell from '@/components/server/U15ServerShell';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

interface Destination {
    uuid: string;
    name: string;
    network: string;
    swarm: boolean;
}

interface DestinationsProps {
    shell: Shell;
    server: ServerSummary;
    destinations: Destination[] | null;
    available: string[] | null;
    functional: boolean;
    canManage: boolean;
}

export default function ServerDestinations({
    shell,
    server,
    destinations,
    available,
    functional,
    canManage,
}: DestinationsProps) {
    const rows = destinations ?? [];
    const networks = available ?? [];
    const form = useForm({ name: '' });
    const base = `/server/${server.uuid}/destinations`;
    const add = (name: string) => {
        form.transform(() => ({ name }));
        form.post(base, { preserveScroll: true });
    };

    return (
        <U15ServerShell shell={shell} server={server} active="destinations">
            <SettingsSection
                title="Destinations"
                description="Docker networks used to isolate and connect resources on this server."
                actions={
                    canManage && functional ? (
                        <Button
                            size="sm"
                            variant="outline"
                            onClick={() => router.get(base, { scan: '1' }, { preserveScroll: true })}
                        >
                            <RefreshCw aria-hidden="true" className="size-3.5" /> Scan networks
                        </Button>
                    ) : null
                }
            >
                {!functional ? (
                    <p className="text-muted-foreground text-[12px]">
                        Validate this server before managing its destinations.
                    </p>
                ) : rows.length === 0 ? (
                    <p className="text-muted-foreground text-[12px]">
                        No destinations. Add a destination or scan the server for existing Docker networks.
                    </p>
                ) : (
                    <div className="flex flex-col">
                        {rows.map((destination) => (
                            <div
                                key={destination.uuid}
                                className="flex items-center gap-3 border-b py-3 last:border-b-0"
                            >
                                <span className="bg-muted text-muted-foreground flex size-9 shrink-0 items-center justify-center rounded-lg border">
                                    <Network aria-hidden="true" className="size-4" />
                                </span>
                                <div className="min-w-0 flex-1">
                                    <p className="truncate text-[13px] font-medium">{destination.network}</p>
                                    <p className="text-muted-foreground mt-0.5 text-[11px]">
                                        {destination.swarm ? 'Docker Swarm' : 'Standalone Docker'}
                                    </p>
                                </div>
                                <Link
                                    href={`/server/${server.uuid}/destinations`}
                                    className="text-muted-foreground text-[11px] underline underline-offset-4"
                                >
                                    {destination.name}
                                </Link>
                            </div>
                        ))}
                    </div>
                )}
            </SettingsSection>

            {networks.length > 0 ? (
                <SettingsSection
                    title="Discovered networks"
                    description="Networks found on the server that are not registered as Coolify destinations."
                >
                    <div className="flex flex-col">
                        {networks.map((network) => (
                            <div
                                key={network}
                                className="flex items-center justify-between gap-4 border-b py-2.5 last:border-b-0"
                            >
                                <div>
                                    <p className="text-[13px] font-medium">{network}</p>
                                    <p className="text-muted-foreground mt-0.5 text-[11px]">Docker network</p>
                                </div>
                                {canManage ? (
                                    <Button size="sm" variant="outline" onClick={() => add(network)}>
                                        Add destination
                                    </Button>
                                ) : null}
                            </div>
                        ))}
                    </div>
                </SettingsSection>
            ) : null}

            {canManage && functional ? (
                <SettingsSection
                    title="New destination"
                    description="Add a Docker network that already exists on the server."
                >
                    <form
                        className="flex max-w-md flex-col gap-2"
                        onSubmit={(event) => {
                            event.preventDefault();
                            add(form.data.name);
                        }}
                    >
                        <Label htmlFor="destination-name">Network name</Label>
                        <div className="flex gap-2">
                            <Input
                                id="destination-name"
                                value={form.data.name}
                                onChange={(event) => form.setData('name', event.target.value)}
                                placeholder="coolify"
                            />
                            <Button type="submit" disabled={form.processing || form.data.name === ''}>
                                Add
                            </Button>
                        </div>
                        {form.errors.name ? <p className="text-error text-[11px]">{form.errors.name}</p> : null}
                    </form>
                </SettingsSection>
            ) : null}
        </U15ServerShell>
    );
}
