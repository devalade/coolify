import { Link } from '@inertiajs/react';
import { AlertTriangle } from 'lucide-react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { Section } from '@/components/settings/fields';
import SharedTabs from '@/components/u23/SharedTabs';
import { Badge } from '@/components/ui/badge';

interface Row {
    key: string;
    scope: string;
    owner: string;
    link: string;
    resources: number;
    updatedAt: string | null;
}

interface Overview {
    scopes: Record<string, { variables: number; owners: number }>;
    recent: Row[];
    used: Row[];
    unused: Row[];
    missing: number;
}

const scopeCards = [
    { key: 'team', label: 'Team', href: '/shared-variables/team', owner: 'team' },
    { key: 'project', label: 'Projects', href: '/shared-variables/projects', owner: 'projects' },
    { key: 'environment', label: 'Environments', href: '/shared-variables/environments', owner: 'environments' },
    { key: 'server', label: 'Servers', href: '/shared-variables/servers', owner: 'servers' },
];

function formatDate(value: string | null) {
    if (!value) {
        return '';
    }
    return new Date(value).toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' });
}

function VariableList({ title, rows, empty, usage }: { title: string; rows: Row[]; empty: string; usage?: boolean }) {
    return (
        <Section title={title}>
            {rows.length === 0 ? (
                <p className="text-muted-foreground text-[13px]">{empty}</p>
            ) : (
                <ul className="divide-y">
                    {rows.map((row) => (
                        <li key={`${row.scope}-${row.owner}-${row.key}`}>
                            <Link
                                href={row.link}
                                className="hover:bg-muted/50 flex items-center justify-between gap-3 px-1 py-2"
                            >
                                <span className="min-w-0">
                                    <span className="block truncate font-mono text-[13px]">{row.key}</span>
                                    <span className="text-muted-foreground block truncate text-[11px]">
                                        {row.scope} · {row.owner}
                                    </span>
                                </span>
                                <span className="text-muted-foreground shrink-0 text-[11px]">
                                    {usage
                                        ? `${row.resources} ${row.resources === 1 ? 'resource' : 'resources'}`
                                        : formatDate(row.updatedAt)}
                                </span>
                            </Link>
                        </li>
                    ))}
                </ul>
            )}
        </Section>
    );
}

export default function SharedVariablesOverview({ shell, overview }: { shell: Shell; overview: Overview }) {
    return (
        <AppShell shell={shell} title="Shared variables">
            <div className="flex flex-col gap-5">
                <header>
                    <h1 className="text-2xl font-semibold tracking-tight">Shared variables</h1>
                    <p className="text-muted-foreground mt-1 text-[13px]">
                        Set a value once for a team, project, environment, or server, and reference it from any
                        resource.
                    </p>
                </header>
                <SharedTabs active="overview" teamWide={shell.teamWide} />

                {overview.missing > 0 ? (
                    <div
                        role="alert"
                        className="flex items-start gap-2 rounded-lg border border-warning/40 bg-warning/10 p-3 text-[13px]"
                    >
                        <AlertTriangle aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-warning" />
                        <p>
                            {overview.missing} {overview.missing === 1 ? 'reference points' : 'references point'} at a
                            shared variable that does not exist. Resources that use them get an empty value.
                        </p>
                    </div>
                ) : null}

                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    {scopeCards.map((card) => {
                        const count = overview.scopes[card.key] ?? { variables: 0, owners: 0 };
                        return (
                            <Link
                                key={card.key}
                                href={card.href}
                                className="bg-card hover:bg-muted/40 rounded-xl border p-4 shadow-sm"
                            >
                                <p className="text-muted-foreground text-[11px] font-medium uppercase tracking-wide">
                                    {card.label}
                                </p>
                                <p className="mt-1 text-2xl font-semibold">{count.variables}</p>
                                <p className="text-muted-foreground text-[12px]">
                                    {count.variables === 1 ? 'variable' : 'variables'}
                                    {card.key === 'team'
                                        ? ''
                                        : ` on ${count.owners} ${count.owners === 1 ? 'owner' : 'owners'}`}
                                </p>
                            </Link>
                        );
                    })}
                </div>

                <div className="grid gap-4 lg:grid-cols-3">
                    <VariableList
                        title="Most used"
                        rows={overview.used}
                        usage
                        empty="No resource uses a shared variable yet."
                    />
                    <VariableList title="Recently changed" rows={overview.recent} empty="No shared variables yet." />
                    <VariableList
                        title="Not used"
                        rows={overview.unused}
                        usage
                        empty="Every shared variable is used by a resource."
                    />
                </div>
                <div className="flex items-center gap-2 text-[12px]">
                    <Badge variant="outline">Tip</Badge>
                    <span className="text-muted-foreground">
                        Reference a variable in a resource with {'{{team.KEY}}'}, {'{{project.KEY}}'},{' '}
                        {'{{environment.KEY}}'}, or {'{{server.KEY}}'}.
                    </span>
                </div>
            </div>
        </AppShell>
    );
}
