import { Link, useForm } from '@inertiajs/react';
import { ArrowLeft, Link2, Plus, Unlink } from 'lucide-react';
import { useCallback, useEffect, useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { Badge } from '@/components/ui/badge';
import { Button, buttonVariants } from '@/components/ui/button';

import { NewTagDialog } from './Index';

interface CanvasNode {
    id: string;
    type: string;
    name: string;
    zone: string;
    context?: string;
    subtitle?: string;
    link?: string | null;
}

interface CanvasLink {
    id: string;
    source: string;
    target: string;
    key: string;
}

interface Payload {
    can_edit: boolean;
    nodes: CanvasNode[];
    links: CanvasLink[];
}

interface Props {
    shell: Shell;
    teamId: number;
    canCreate: boolean;
    select: string;
}

const API = '/canvas/api/tags/canvas';

function xsrf(): string {
    const cookie = document.cookie
        .split('; ')
        .find((item) => item.startsWith('XSRF-TOKEN='))
        ?.slice('XSRF-TOKEN='.length);

    return cookie ? decodeURIComponent(cookie) : '';
}

/** The canvas API answers the session of the open team: the page sends it with every call. */
async function canvasCall(teamId: number, method: string, path: string, body?: unknown): Promise<Response> {
    return fetch(path, {
        method,
        headers: {
            Accept: 'application/json',
            'X-Canvas-Team': String(teamId),
            'X-XSRF-TOKEN': xsrf(),
            ...(body === undefined ? {} : { 'Content-Type': 'application/json' }),
        },
        body: body === undefined ? undefined : JSON.stringify(body),
    });
}

/** The tags canvas of App\Livewire\Tags\Canvas: tags on one side, the resources that carry them on the other. */
export default function TagsCanvas({ shell, teamId, canCreate, select }: Props) {
    const [payload, setPayload] = useState<Payload | null>(null);
    const [error, setError] = useState<string | null>(null);
    const [source, setSource] = useState(select);
    const [busy, setBusy] = useState(false);
    const [creating, setCreating] = useState(false);
    const form = useForm({ name: '' });

    const load = useCallback(async () => {
        const response = await canvasCall(teamId, 'GET', API);
        if (!response.ok) {
            setError(response.status === 403 ? 'You cannot view the tags canvas.' : 'The canvas could not be loaded.');

            return;
        }
        setPayload((await response.json()) as Payload);
        setError(null);
    }, [teamId]);

    useEffect(() => {
        void load();
    }, [load]);

    const connect = async (target: string) => {
        setBusy(true);
        const response = await canvasCall(teamId, 'POST', `${API}/links`, { source, target });
        setBusy(false);
        if (!response.ok) {
            setError('The tag could not be added to the resource.');

            return;
        }
        await load();
    };

    const disconnect = async (link: CanvasLink) => {
        setBusy(true);
        const response = await canvasCall(teamId, 'DELETE', `${API}/links/${encodeURIComponent(link.id)}`);
        setBusy(false);
        if (!response.ok) {
            setError('The tag could not be removed from the resource.');

            return;
        }
        await load();
    };

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.post('/tags');
    };

    const nodes = payload?.nodes ?? [];
    const links = payload?.links ?? [];
    const tags = nodes.filter((node) => node.type === 'tag');
    const resources = nodes.filter((node) => node.type !== 'tag');
    const editable = payload?.can_edit ?? false;
    const tagged = resources.filter((node) => links.some((link) => link.target === node.id));
    const others = resources.filter((node) => !links.some((link) => link.target === node.id));

    return (
        <AppShell shell={shell} title="Tags canvas" breadcrumb={[{ label: 'Tags', href: '/tags' }]}>
            <div className="flex min-w-0 flex-col gap-4">
                <header className="flex flex-wrap items-start justify-between gap-3">
                    <div>
                        <h1 className="text-2xl font-semibold tracking-tight">Tags</h1>
                        <p className="text-muted-foreground mt-1 text-[13px]">
                            Select a tag, then pick the resources that carry it.
                        </p>
                    </div>
                    <div className="flex items-center gap-2">
                        <Link href="/tags?view=grid" className={buttonVariants({ variant: 'outline', size: 'sm' })}>
                            <ArrowLeft aria-hidden="true" className="size-3.5" />
                            List view
                        </Link>
                        {canCreate ? (
                            <Button size="sm" onClick={() => setCreating(true)}>
                                <Plus aria-hidden="true" className="size-3.5" />
                                New tag
                            </Button>
                        ) : null}
                    </div>
                </header>

                {error ? (
                    <p role="alert" className="bg-card text-destructive-foreground rounded-xl border p-4 text-[13px]">
                        {error}
                    </p>
                ) : null}
                {payload === null && error === null ? (
                    <p className="text-muted-foreground text-[13px]">Loading the canvas...</p>
                ) : null}

                {payload !== null ? (
                    <div className="grid gap-4 lg:grid-cols-[minmax(0,18rem)_minmax(0,1fr)]">
                        <section className="bg-card rounded-xl border">
                            <h2 className="border-b px-4 py-3 text-[13px] font-semibold">Tags</h2>
                            {tags.length === 0 ? (
                                <p className="text-muted-foreground p-4 text-[13px]">No tags yet.</p>
                            ) : (
                                <ul className="divide-y">
                                    {tags.map((node) => (
                                        <li key={node.id}>
                                            <button
                                                type="button"
                                                aria-pressed={source === node.id}
                                                disabled={!editable}
                                                onClick={() => setSource(source === node.id ? '' : node.id)}
                                                className={
                                                    'flex w-full items-center justify-between px-4 py-2.5 text-left ' +
                                                    (source === node.id ? 'bg-muted' : 'hover:bg-muted/50')
                                                }
                                            >
                                                <span className="text-[13px] font-medium">{node.name}</span>
                                                {node.link ? (
                                                    <a
                                                        href={node.link}
                                                        className="text-muted-foreground text-[11px] hover:underline"
                                                        onClick={(event) => event.stopPropagation()}
                                                    >
                                                        Open
                                                    </a>
                                                ) : null}
                                            </button>
                                        </li>
                                    ))}
                                </ul>
                            )}
                        </section>

                        <div className="flex flex-col gap-4">
                            <ResourceList title="Tagged resources" empty="No resource has a tag yet.">
                                {tagged.map((node) => (
                                    <li key={node.id} className="px-4 py-2.5">
                                        <div className="flex flex-wrap items-center justify-between gap-2">
                                            <div className="min-w-0">
                                                <span className="text-[13px] font-medium">{node.name}</span>
                                                <span className="text-muted-foreground ml-2 text-[11px]">
                                                    {node.context}
                                                </span>
                                            </div>
                                            <ul className="flex flex-wrap gap-1.5">
                                                {links
                                                    .filter((link) => link.target === node.id)
                                                    .map((link) => (
                                                        <li key={link.id} className="flex items-center gap-1">
                                                            <Badge variant="secondary">{link.key}</Badge>
                                                            {editable ? (
                                                                <Button
                                                                    size="icon"
                                                                    variant="ghost"
                                                                    className="size-6"
                                                                    disabled={busy}
                                                                    aria-label={`Remove ${link.key} from ${node.name}`}
                                                                    onClick={() => void disconnect(link)}
                                                                >
                                                                    <Unlink aria-hidden="true" className="size-3" />
                                                                </Button>
                                                            ) : null}
                                                        </li>
                                                    ))}
                                            </ul>
                                        </div>
                                    </li>
                                ))}
                            </ResourceList>
                            <ResourceList title="Other resources" empty="No other resources.">
                                {others.map((node) => (
                                    <li key={node.id} className="flex items-center justify-between gap-2 px-4 py-2.5">
                                        <div className="min-w-0">
                                            <span className="text-[13px] font-medium">{node.name}</span>
                                            <span className="text-muted-foreground ml-2 text-[11px]">
                                                {node.context}
                                            </span>
                                        </div>
                                        {editable ? (
                                            <Button
                                                size="sm"
                                                variant="outline"
                                                disabled={busy || source === ''}
                                                onClick={() => void connect(node.id)}
                                            >
                                                <Link2 aria-hidden="true" className="size-3.5" />
                                                Add tag
                                            </Button>
                                        ) : null}
                                    </li>
                                ))}
                            </ResourceList>
                        </div>
                    </div>
                ) : null}
            </div>

            <NewTagDialog open={creating} onOpenChange={setCreating} form={form} onSubmit={submit} />
        </AppShell>
    );
}

function ResourceList({ title, empty, children }: { title: string; empty: string; children: React.ReactNode[] }) {
    return (
        <section className="bg-card rounded-xl border">
            <h2 className="border-b px-4 py-3 text-[13px] font-semibold">{title}</h2>
            {children.length === 0 ? (
                <p className="text-muted-foreground p-4 text-[13px]">{empty}</p>
            ) : (
                <ul className="divide-y">{children}</ul>
            )}
        </section>
    );
}
