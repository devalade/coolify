import { Link, router, useForm } from '@inertiajs/react';
import { AlertTriangle } from 'lucide-react';
import { useMemo, useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { Section, TextField } from '@/components/settings/fields';
import U23Tabs from '@/components/u23/Tabs';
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

interface Destination {
    uuid: string;
    name: string;
    network: string;
    serverIp: string;
    serverName: string;
    type: string;
    isSwarm: boolean;
    isDefault: boolean;
    canUpdate: boolean;
    canDelete: boolean;
}

interface Resource {
    uuid: string;
    type: string;
    name: string;
    project: string;
    environment: string;
    url: string;
}

interface Props {
    shell: Shell;
    destination: Destination;
    tab: 'general' | 'resources' | 'danger';
    resources?: Resource[];
}

export default function DestinationShow({ shell, destination, tab, resources = [] }: Props) {
    const base = `/destination/${destination.uuid}`;
    const tabs = [
        { key: 'general', label: 'General', href: base },
        { key: 'resources', label: 'Resources', href: `${base}/resources`, show: !destination.isSwarm },
        { key: 'danger', label: 'Danger Zone', href: `${base}/danger` },
    ];

    return (
        <AppShell
            shell={shell}
            title={destination.name}
            breadcrumb={[
                { label: 'Destinations', href: '/destinations' },
                { label: destination.name, href: base },
            ]}
        >
            <div className="flex flex-col gap-5">
                <header>
                    <div className="flex flex-wrap items-center gap-2">
                        <h1 className="text-2xl font-semibold tracking-tight">{destination.name}</h1>
                        <Badge variant={destination.isSwarm ? 'outline' : 'secondary'}>{destination.type}</Badge>
                    </div>
                    <p className="text-muted-foreground mt-1 text-[13px]">
                        {destination.isSwarm
                            ? 'Deprecated Docker Swarm network'
                            : `Docker network on ${destination.serverName || 'server'}`}
                    </p>
                </header>
                <U23Tabs label="Destination" active={tab} tabs={tabs} />

                {destination.isSwarm ? (
                    <div
                        role="alert"
                        className="flex items-start gap-2 rounded-lg border border-warning/40 bg-warning/10 p-3 text-[13px]"
                    >
                        <AlertTriangle aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-warning" />
                        <div>
                            <p className="font-medium">Docker Swarm support is deprecated</p>
                            <p className="text-muted-foreground text-[12px]">
                                Swarm destinations keep working, but new features will not support them.
                            </p>
                        </div>
                    </div>
                ) : null}

                {tab === 'general' ? <General destination={destination} /> : null}
                {tab === 'resources' ? <Resources resources={resources} /> : null}
                {tab === 'danger' ? <Danger destination={destination} /> : null}
            </div>
        </AppShell>
    );
}

function General({ destination }: { destination: Destination }) {
    const form = useForm({ name: destination.name });
    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.patch(`/destination/${destination.uuid}`, { preserveScroll: true });
    };

    return (
        <form onSubmit={submit}>
            <Section
                title="General"
                description={
                    destination.isSwarm
                        ? 'Deprecated Docker Swarm network.'
                        : 'Docker network used to connect deployed resources.'
                }
                footer={
                    destination.canUpdate ? (
                        <Button type="submit" disabled={form.processing}>
                            Save
                        </Button>
                    ) : null
                }
            >
                <div className="grid gap-4 sm:grid-cols-2">
                    <TextField
                        id="destination-edit-name"
                        label="Name"
                        value={form.data.name}
                        error={form.errors.name}
                        disabled={!destination.canUpdate}
                        onChange={(value) => form.setData('name', value)}
                    />
                    <div className="grid content-start gap-1.5">
                        <Label htmlFor="destination-server-ip">Server IP</Label>
                        <Input id="destination-server-ip" readOnly value={destination.serverIp} />
                    </div>
                    {!destination.isSwarm ? (
                        <div className="grid content-start gap-1.5 sm:col-span-2">
                            <Label htmlFor="destination-network">Docker network</Label>
                            <Input id="destination-network" readOnly value={destination.network} />
                        </div>
                    ) : null}
                </div>
            </Section>
        </form>
    );
}

function Resources({ resources }: { resources: Resource[] }) {
    const [search, setSearch] = useState('');
    const rows = useMemo(() => {
        const query = search.trim().toLowerCase();
        return resources.filter(
            (resource) =>
                query === '' ||
                [resource.type, resource.name, resource.project, resource.environment].some((value) =>
                    value.toLowerCase().includes(query),
                ),
        );
    }, [resources, search]);

    return (
        <Section
            title="Resources"
            description="Applications, services, and databases deployed to this network."
            actions={
                <Input
                    type="search"
                    aria-label="Search resources"
                    placeholder="Search resources"
                    className="h-8 w-48"
                    value={search}
                    onChange={(event) => setSearch(event.target.value)}
                />
            }
        >
            {resources.length === 0 ? (
                <p className="text-muted-foreground py-4 text-center text-[13px]">No resources use this destination.</p>
            ) : rows.length === 0 ? (
                <p className="text-muted-foreground py-4 text-center text-[13px]">No resources match your search.</p>
            ) : (
                <ul className="divide-y">
                    {rows.map((resource) => (
                        <li key={`${resource.type}-${resource.uuid}`}>
                            <Link
                                href={resource.url || '#'}
                                className="hover:bg-muted/50 grid items-center gap-2 px-1 py-2.5 sm:grid-cols-[6rem_minmax(0,1fr)_minmax(0,1fr)]"
                            >
                                <Badge variant="outline">{resource.type}</Badge>
                                <span className="truncate text-[13px] font-medium">{resource.name}</span>
                                <span className="text-muted-foreground truncate text-[12px]">
                                    {resource.project} / {resource.environment}
                                </span>
                            </Link>
                        </li>
                    ))}
                </ul>
            )}
        </Section>
    );
}

function Danger({ destination }: { destination: Destination }) {
    const [confirming, setConfirming] = useState(false);
    const [typed, setTyped] = useState('');
    const disabled = destination.isDefault || !destination.canDelete;

    return (
        <Section title="Danger zone" description="Destructive actions for this destination cannot be undone.">
            <div className="flex flex-wrap items-start justify-between gap-4">
                <div className="max-w-xl text-[13px]">
                    <p>
                        Permanently delete <strong>{destination.name}</strong> from Coolify. The Docker network is also
                        removed from the server.
                    </p>
                    <p className="text-muted-foreground mt-2 text-xs">
                        Delete or move every attached resource before deleting this destination.
                    </p>
                    {destination.isDefault ? (
                        <p className="text-muted-foreground mt-2 text-xs">
                            The default Coolify destination cannot be deleted.
                        </p>
                    ) : null}
                </div>
                <Button variant="destructive" disabled={disabled} onClick={() => setConfirming(true)}>
                    Delete destination
                </Button>
            </div>

            <Dialog open={confirming} onOpenChange={setConfirming}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Confirm Destination Deletion?</DialogTitle>
                        <DialogDescription>
                            This permanently deletes the destination and its Docker network.
                        </DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-1.5">
                        <Label htmlFor="destination-delete-confirm">
                            Please confirm by entering the Destination Name below
                        </Label>
                        <Input
                            id="destination-delete-confirm"
                            value={typed}
                            placeholder={destination.name}
                            onChange={(event) => setTyped(event.target.value)}
                        />
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setConfirming(false)}>
                            Cancel
                        </Button>
                        <Button
                            variant="destructive"
                            disabled={typed !== destination.name}
                            onClick={() => router.delete(`/destination/${destination.uuid}`)}
                        >
                            Permanently Delete
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </Section>
    );
}
