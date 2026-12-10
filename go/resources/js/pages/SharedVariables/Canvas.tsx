import { Link } from '@inertiajs/react';
import { ArrowLeft, Link2, Unlink } from 'lucide-react';
import { useCallback, useEffect, useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { getJSON, postJSON } from '@/components/shared/u11-http';
import { Badge } from '@/components/ui/badge';
import { Button, buttonVariants } from '@/components/ui/button';

interface CanvasNode {
    id: string;
    type: string;
    name: string;
    subtitle?: string;
    reference?: string;
    missing?: boolean;
    zone: string;
    context?: string;
    link?: string | null;
}

interface CanvasLink {
    id: string;
    source: string;
    target: string;
    key: string;
    keys: string[];
    label: string | null;
    removable: boolean;
    missing: boolean;
}

interface Payload {
    title: string;
    can_edit: boolean;
    nodes: CanvasNode[];
    links: CanvasLink[];
}

interface Props {
    shell: Shell;
    scope: { kind: string; title: string; subtitle: string; pageUrl: string; apiPath: string };
    canUpdate: boolean;
}

function csrf() {
    const cookie = document.cookie
        .split('; ')
        .find((item) => item.startsWith('XSRF-TOKEN='))
        ?.slice('XSRF-TOKEN='.length);
    return cookie ? decodeURIComponent(cookie) : '';
}

/** The connect canvas of a scope: its variables, and the resources that use them. */
export default function SharedVariablesCanvas({ shell, scope, canUpdate }: Props) {
    // The canvas API runs as the session user for the team the canvas shows.
    const team = { 'X-Canvas-Team': String(shell.team.id) };
    const [payload, setPayload] = useState<Payload | null>(null);
    const [error, setError] = useState<string | null>(null);
    const [source, setSource] = useState<string>('');
    const [busy, setBusy] = useState(false);

    const load = useCallback(async () => {
        const result = await getJSON<Payload>(scope.apiPath, undefined, team);
        if (result.ok && result.data) {
            setPayload(result.data);
            setError(null);
        } else {
            setError(result.status === 403 ? 'You cannot view these variables.' : 'The canvas could not be loaded.');
        }
    }, [scope.apiPath, shell.team.id]);

    useEffect(() => {
        void load();
    }, [load]);

    const connect = async (target: string) => {
        if (source === '') {
            return;
        }
        setBusy(true);
        const result = await postJSON(`${scope.apiPath}/links`, { source, target }, team);
        setBusy(false);
        if (!result.ok) {
            setError('The resource could not be connected.');
            return;
        }
        await load();
    };

    const disconnect = async (link: CanvasLink) => {
        setBusy(true);
        const response = await fetch(`${scope.apiPath}/links/${encodeURIComponent(link.id)}`, {
            method: 'DELETE',
            headers: { Accept: 'application/json', 'X-XSRF-TOKEN': csrf(), ...team },
        });
        setBusy(false);
        if (!response.ok) {
            setError('The connection could not be removed.');
            return;
        }
        await load();
    };

    const nodes = payload?.nodes ?? [];
    const links = payload?.links ?? [];
    const variables = nodes.filter((node) => node.type === 'variable');
    const resources = nodes.filter((node) => node.type !== 'variable');
    const editable = canUpdate && (payload?.can_edit ?? false);
    const linksOf = (id: string) => links.filter((link) => link.target === id);
    const used = resources.filter((node) => linksOf(node.id).length > 0);
    const others = resources.filter((node) => linksOf(node.id).length === 0);

    return (
        <AppShell shell={shell} title={`${scope.title} canvas`}>
            <div className="flex min-w-0 flex-col gap-4">
                <header className="flex flex-wrap items-start justify-between gap-3">
                    <div>
                        <h1 className="text-2xl font-semibold tracking-tight">{scope.title}</h1>
                        <p className="text-muted-foreground mt-1 text-[13px]">{scope.subtitle}</p>
                    </div>
                    <Link href={scope.pageUrl} className={buttonVariants({ variant: 'outline', size: 'sm' })}>
                        <ArrowLeft aria-hidden="true" className="size-3.5" />
                        Variables list
                    </Link>
                </header>

                {error ? (
                    <p role="alert" className="text-destructive-foreground bg-card rounded-xl border p-4 text-[13px]">
                        {error}
                    </p>
                ) : null}
                {payload === null && error === null ? (
                    <p className="text-muted-foreground text-[13px]">Loading the canvas...</p>
                ) : null}

                {payload !== null ? (
                    <div className="grid gap-4 lg:grid-cols-[minmax(0,18rem)_minmax(0,1fr)]">
                        <section className="bg-card rounded-xl border">
                            <h2 className="border-b px-4 py-3 text-[13px] font-semibold">Variables</h2>
                            {variables.length === 0 ? (
                                <p className="text-muted-foreground p-4 text-[13px]">No variables yet.</p>
                            ) : (
                                <ul className="divide-y">
                                    {variables.map((node) => (
                                        <li key={node.id}>
                                            <button
                                                type="button"
                                                aria-pressed={source === node.id}
                                                disabled={!editable || node.missing === true}
                                                onClick={() => setSource(source === node.id ? '' : node.id)}
                                                className={
                                                    'flex w-full flex-col items-start px-4 py-2.5 text-left ' +
                                                    (source === node.id ? 'bg-muted' : 'hover:bg-muted/50')
                                                }
                                            >
                                                <span className="font-mono text-[13px]">{node.name}</span>
                                                <span className="text-muted-foreground text-[11px]">
                                                    {node.missing ? 'Deleted shared variable' : node.subtitle}
                                                </span>
                                            </button>
                                        </li>
                                    ))}
                                </ul>
                            )}
                            {editable ? (
                                <p className="text-muted-foreground border-t p-3 text-[11px]">
                                    Select a variable, then pick a resource to connect it.
                                </p>
                            ) : null}
                        </section>

                        <div className="flex flex-col gap-4">
                            <section className="bg-card rounded-xl border">
                                <h2 className="border-b px-4 py-3 text-[13px] font-semibold">Using these variables</h2>
                                {used.length === 0 ? (
                                    <p className="text-muted-foreground p-4 text-[13px]">
                                        No resource uses these variables yet.
                                    </p>
                                ) : (
                                    <ul className="divide-y">
                                        {used.map((node) => (
                                            <li key={node.id} className="px-4 py-2.5">
                                                <div className="flex flex-wrap items-center justify-between gap-2">
                                                    <div className="min-w-0">
                                                        <span className="text-[13px] font-medium">{node.name}</span>
                                                        <span className="text-muted-foreground ml-2 text-[11px]">
                                                            {node.context}
                                                        </span>
                                                    </div>
                                                    <ul className="flex flex-wrap gap-1.5">
                                                        {linksOf(node.id).map((link) => (
                                                            <li key={link.id} className="flex items-center gap-1">
                                                                <Badge
                                                                    variant={link.missing ? 'destructive' : 'secondary'}
                                                                >
                                                                    {link.label ?? link.key}
                                                                </Badge>
                                                                {editable && link.removable ? (
                                                                    <Button
                                                                        size="icon"
                                                                        variant="ghost"
                                                                        className="size-6"
                                                                        disabled={busy}
                                                                        aria-label={`Disconnect ${link.key} from ${node.name}`}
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
                                    </ul>
                                )}
                            </section>
                            <section className="bg-card rounded-xl border">
                                <h2 className="border-b px-4 py-3 text-[13px] font-semibold">Other resources</h2>
                                {others.length === 0 ? (
                                    <p className="text-muted-foreground p-4 text-[13px]">No other resources.</p>
                                ) : (
                                    <ul className="divide-y">
                                        {others.map((node) => (
                                            <li
                                                key={node.id}
                                                className="flex items-center justify-between gap-2 px-4 py-2.5"
                                            >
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
                                                        Connect
                                                    </Button>
                                                ) : null}
                                            </li>
                                        ))}
                                    </ul>
                                )}
                            </section>
                        </div>
                    </div>
                ) : null}
            </div>
        </AppShell>
    );
}
