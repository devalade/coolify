import { Link, router, usePoll } from '@inertiajs/react';
import { Link2, Network, Rocket, Trash2 } from 'lucide-react';
import { useEffect, useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { Badge } from '@/components/ui/badge';
import { Button, buttonVariants } from '@/components/ui/button';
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

interface Resource {
    uuid: string;
    name: string;
    kind: 'application' | 'service';
    description: string;
    context: string;
    href: string;
}

interface Deployment {
    id: number;
    applicationName: string;
    serverName: string;
    status: string;
    url: string;
}

interface ConnectGroup {
    context: string;
    resources: { uuid: string; name: string; tagged: boolean; canUpdate: boolean }[];
}

interface Props {
    shell: Shell;
    tag: { id: number; uuid: string; name: string };
    webhook: string;
    resources: Resource[];
    deployments: Deployment[];
    canDelete: boolean;
    connectable?: ConnectGroup[];
}

type SortKey = 'resource' | 'server' | 'status';

const REFRESH = ['resources', 'deployments', 'connectable'];

/** One tag: the deploy webhook, its resources, the active deployments, and bulk redeploy. */
export default function TagsShow({ shell, tag, webhook, resources, deployments, canDelete, connectable }: Props) {
    const [connecting, setConnecting] = useState(false);
    const [confirm, setConfirm] = useState<'redeploy' | 'delete' | null>(null);
    const [sort, setSort] = useState<{ key: SortKey; direction: 1 | -1 } | null>(null);

    const { start, stop } = usePoll(5000, { only: ['deployments'] }, { autoStart: false });
    useEffect(() => {
        start();

        return stop;
    }, [start, stop]);

    useEffect(() => {
        if (connecting) {
            router.reload({ only: ['connectable'] });
        }
    }, [connecting]);

    const applications = resources.filter((resource) => resource.kind === 'application').length;
    const base = `/tags/${encodeURIComponent(tag.name)}`;

    const sorted = [...deployments];
    if (sort) {
        const field = { resource: 'applicationName', server: 'serverName', status: 'status' }[sort.key] as
            | 'applicationName'
            | 'serverName'
            | 'status';
        sorted.sort(
            (first, second) =>
                sort.direction * first[field].localeCompare(second[field], undefined, { sensitivity: 'base' }) ||
                first.id - second.id,
        );
    }
    const toggleSort = (key: SortKey) =>
        setSort((current) =>
            current?.key === key && current.direction === 1 ? { key, direction: -1 } : { key, direction: 1 },
        );

    const toggleResource = (uuid: string) => {
        router.post(
            `${base}/resources/${uuid}/toggle`,
            {},
            { preserveScroll: true, preserveState: true, only: REFRESH },
        );
    };

    return (
        <AppShell shell={shell} title={tag.name} breadcrumb={[{ label: 'Tags', href: '/tags' }]}>
            <div className="flex min-w-0 flex-col gap-5">
                <header className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0">
                        <h1 className="truncate text-2xl font-semibold tracking-tight">{tag.name}</h1>
                        <p className="text-muted-foreground mt-1 text-[13px]">
                            Manage webhook deploys and resources for this tag
                        </p>
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                        <Button size="sm" variant="outline" onClick={() => setConnecting(true)}>
                            <Link2 aria-hidden="true" className="size-3.5" />
                            Connect to resources
                        </Button>
                        <Link
                            href={`/canvas/tags?select=${encodeURIComponent(`tag:${tag.uuid}`)}`}
                            className={buttonVariants({ variant: 'outline', size: 'sm' })}
                        >
                            <Network aria-hidden="true" className="size-3.5" />
                            Connect in canvas
                        </Link>
                        {canDelete ? (
                            <Button size="sm" variant="outline" onClick={() => setConfirm('delete')}>
                                <Trash2 aria-hidden="true" className="size-3.5" />
                                Delete
                            </Button>
                        ) : null}
                        <Button size="sm" onClick={() => setConfirm('redeploy')}>
                            <Rocket aria-hidden="true" className="size-3.5" />
                            Redeploy all
                        </Button>
                    </div>
                </header>

                <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                    <Stat label="Resources" value={resources.length} note="Applications & services" />
                    <Stat label="Applications" value={applications} note="Using this tag" />
                    <Stat label="Active deployments" value={deployments.length} note="Queued or running" />
                </div>

                <section className="bg-card rounded-xl border p-4">
                    <h2 className="text-[13px] font-semibold">Deploy webhook</h2>
                    <p className="text-muted-foreground mt-0.5 text-[12px]">
                        Use this webhook to deploy every resource with this tag.
                    </p>
                    <div className="mt-3 grid gap-1.5">
                        <Label htmlFor="tag-webhook">Deploy webhook URL</Label>
                        <Input id="tag-webhook" readOnly value={webhook} className="font-mono" />
                    </div>
                </section>

                <section className="bg-card rounded-xl border p-4">
                    <h2 className="text-[13px] font-semibold">Resources</h2>
                    <p className="text-muted-foreground mt-0.5 text-[12px]">
                        {resources.length} {resources.length === 1 ? 'resource uses' : 'resources use'} this tag.
                    </p>
                    {resources.length === 0 ? (
                        <p className="text-muted-foreground mt-3 text-[12px]">
                            No resources use this tag. Connect this tag to resources to see them here.
                        </p>
                    ) : (
                        <div className="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                            {resources.map((resource) => (
                                <Link
                                    key={resource.uuid}
                                    href={resource.href}
                                    className="hover:bg-muted/50 flex min-h-24 flex-col rounded-lg border p-3 transition-colors"
                                >
                                    <span className="truncate text-[12px] font-semibold">{resource.name}</span>
                                    <span className="text-muted-foreground mt-0.5 truncate text-[11px]">
                                        {resource.context}
                                    </span>
                                    <span className="text-muted-foreground mt-auto truncate pt-3 text-[11px]">
                                        {resource.description}
                                    </span>
                                </Link>
                            ))}
                        </div>
                    )}
                </section>

                <section className="bg-card rounded-xl border">
                    <div className="border-b p-4">
                        <h2 className="text-[13px] font-semibold">Active deployments</h2>
                        <p className="text-muted-foreground mt-0.5 text-[12px]">
                            Queued and running deployments for applications using this tag.
                        </p>
                    </div>
                    {deployments.length === 0 ? (
                        <p className="text-muted-foreground p-4 text-[12px]">
                            No active deployments. Deployments will appear here while they are queued or running.
                        </p>
                    ) : (
                        <div className="overflow-x-auto">
                            <div className="text-muted-foreground grid min-w-[620px] grid-cols-[minmax(0,1fr)_minmax(10rem,.55fr)_7rem] border-b px-4 py-2.5 text-[11px] font-medium">
                                <SortHeader
                                    label="Resource"
                                    active={sort?.key === 'resource'}
                                    onClick={() => toggleSort('resource')}
                                />
                                <SortHeader
                                    label="Server"
                                    active={sort?.key === 'server'}
                                    onClick={() => toggleSort('server')}
                                />
                                <SortHeader
                                    label="Status"
                                    active={sort?.key === 'status'}
                                    onClick={() => toggleSort('status')}
                                />
                            </div>
                            {sorted.map((deployment) => (
                                <Link
                                    key={deployment.id}
                                    href={deployment.url}
                                    className="hover:bg-muted/50 grid min-h-12 min-w-[620px] grid-cols-[minmax(0,1fr)_minmax(10rem,.55fr)_7rem] items-center border-b px-4 py-2.5 text-[12px] last:border-b-0"
                                >
                                    <span className="truncate font-medium">{deployment.applicationName}</span>
                                    <span className="text-muted-foreground truncate">{deployment.serverName}</span>
                                    <span>
                                        <Badge variant={deployment.status === 'in_progress' ? 'default' : 'outline'}>
                                            {deployment.status === 'in_progress' ? 'In progress' : 'Queued'}
                                        </Badge>
                                    </span>
                                </Link>
                            ))}
                        </div>
                    )}
                </section>
            </div>

            <Dialog open={connecting} onOpenChange={setConnecting}>
                <DialogContent className="max-h-[80vh] overflow-y-auto">
                    <DialogHeader>
                        <DialogTitle>Connect to resources</DialogTitle>
                        <DialogDescription>Add this tag to resources, or remove it.</DialogDescription>
                    </DialogHeader>
                    {connectable === undefined ? (
                        <p className="text-muted-foreground text-[12px]">Loading resources...</p>
                    ) : connectable.length === 0 ? (
                        <p className="text-muted-foreground text-[12px]">
                            No resources yet. Create a resource in a project first.
                        </p>
                    ) : (
                        connectable.map((group) => (
                            <div key={group.context} className="mb-3 last:mb-0">
                                <p className="text-muted-foreground mb-1.5 truncate text-[11px] font-medium">
                                    {group.context}
                                </p>
                                <ul className="flex flex-col gap-1">
                                    {group.resources.map((resource) => (
                                        <li
                                            key={resource.uuid}
                                            className="flex items-center gap-2.5 rounded-md border px-3 py-2 text-[13px]"
                                        >
                                            <Checkbox
                                                id={`connect-${resource.uuid}`}
                                                checked={resource.tagged}
                                                disabled={!resource.canUpdate}
                                                onCheckedChange={() => toggleResource(resource.uuid)}
                                            />
                                            <Label htmlFor={`connect-${resource.uuid}`} className="min-w-0 truncate">
                                                {resource.name}
                                            </Label>
                                        </li>
                                    ))}
                                </ul>
                            </div>
                        ))
                    )}
                </DialogContent>
            </Dialog>

            <ConfirmDialog
                open={confirm === 'redeploy'}
                onOpenChange={(open) => setConfirm(open ? 'redeploy' : null)}
                title="Redeploy all resources with this tag?"
                actions={[
                    'All resources with this tag will be redeployed.',
                    'During redeploy resources will be temporarily unavailable.',
                ]}
                tagName={tag.name}
                submitLabel="Redeploy all"
                onConfirm={() => {
                    router.post(`${base}/redeploy`, {}, { preserveScroll: true, onFinish: () => setConfirm(null) });
                }}
            />
            <ConfirmDialog
                open={confirm === 'delete'}
                onOpenChange={(open) => setConfirm(open ? 'delete' : null)}
                title="Delete this tag?"
                actions={[
                    'The tag will be removed from every resource.',
                    'The deploy webhook of this tag will stop working.',
                ]}
                tagName={tag.name}
                submitLabel="Delete tag"
                destructive
                onConfirm={() => router.delete(base)}
            />
        </AppShell>
    );
}

function Stat({ label, value, note }: { label: string; value: number; note: string }) {
    return (
        <div className="bg-card rounded-xl border p-3">
            <p className="text-muted-foreground text-[11px] font-medium">{label}</p>
            <p className="mt-1 text-[20px] font-semibold tracking-tight">{value}</p>
            <p className="text-muted-foreground mt-0.5 text-[11px]">{note}</p>
        </div>
    );
}

function SortHeader({ label, active, onClick }: { label: string; active: boolean; onClick: () => void }) {
    return (
        <button type="button" onClick={onClick} className={active ? 'text-foreground text-left' : 'text-left'}>
            {label}
        </button>
    );
}

function ConfirmDialog({
    open,
    onOpenChange,
    title,
    actions,
    tagName,
    submitLabel,
    destructive,
    onConfirm,
}: {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    title: string;
    actions: string[];
    tagName: string;
    submitLabel: string;
    destructive?: boolean;
    onConfirm: () => void;
}) {
    const [typed, setTyped] = useState('');

    return (
        <Dialog
            open={open}
            onOpenChange={(next) => {
                setTyped('');
                onOpenChange(next);
            }}
        >
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{title}</DialogTitle>
                    <DialogDescription>
                        Please confirm the execution of the actions by entering the Tag Name below.
                    </DialogDescription>
                </DialogHeader>
                <ul className="list-disc pl-5 text-[13px]">
                    {actions.map((action) => (
                        <li key={action}>{action}</li>
                    ))}
                </ul>
                <div className="grid gap-1.5">
                    <Label htmlFor="tag-confirm">Tag Name ({tagName})</Label>
                    <Input id="tag-confirm" value={typed} onChange={(event) => setTyped(event.target.value)} />
                </div>
                <DialogFooter>
                    <Button
                        variant={destructive ? 'destructive' : 'default'}
                        disabled={typed !== tagName}
                        onClick={onConfirm}
                    >
                        {submitLabel}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
