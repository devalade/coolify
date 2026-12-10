import { Link } from '@inertiajs/react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import SharedTabs from '@/components/u23/SharedTabs';

interface Item {
    uuid: string;
    name: string;
    description: string;
    href: string;
}

interface Group {
    name: string;
    items: Item[];
}

const copy: Record<string, { title: string; lead: string; empty: string }> = {
    project: {
        title: 'Project variables',
        lead: 'Shared by every environment of a project.',
        empty: 'No projects yet.',
    },
    environment: {
        title: 'Environment variables',
        lead: 'Shared by every resource of an environment.',
        empty: 'No environments yet.',
    },
    server: {
        title: 'Server variables',
        lead: 'Shared by every resource that runs on a server.',
        empty: 'No servers yet.',
    },
};

export default function SharedVariablesList({ shell, kind, groups }: { shell: Shell; kind: string; groups: Group[] }) {
    const text = copy[kind] ?? copy.project;
    const empty = groups.every((group) => group.items.length === 0);

    return (
        <AppShell shell={shell} title={text.title}>
            <div className="flex flex-col gap-5">
                <header>
                    <h1 className="text-2xl font-semibold tracking-tight">{text.title}</h1>
                    <p className="text-muted-foreground mt-1 text-[13px]">{text.lead}</p>
                </header>
                <SharedTabs active={kind} teamWide={shell.teamWide} />

                {empty ? (
                    <p className="text-muted-foreground bg-card rounded-xl border p-6 text-center text-[13px]">
                        {text.empty}
                    </p>
                ) : (
                    groups.map((group) => (
                        <section key={group.name} className="flex flex-col gap-2">
                            {group.name ? <h2 className="text-[13px] font-semibold">{group.name}</h2> : null}
                            <ul className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                                {group.items.map((item) => (
                                    <li key={item.uuid}>
                                        <Link
                                            href={item.href}
                                            className="bg-card hover:bg-muted/40 block min-h-16 rounded-xl border p-4 shadow-sm"
                                        >
                                            <span className="block truncate text-[13px] font-semibold">
                                                {item.name}
                                            </span>
                                            <span className="text-muted-foreground mt-0.5 line-clamp-2 block text-[12px]">
                                                {item.description || 'No description'}
                                            </span>
                                        </Link>
                                    </li>
                                ))}
                            </ul>
                        </section>
                    ))
                )}
            </div>
        </AppShell>
    );
}
