import { Link } from '@inertiajs/react';
import {
    Boxes,
    Cloud,
    Database,
    FileCode,
    FolderKanban,
    Globe,
    Layers,
    Plus,
    Server as ServerIcon,
} from 'lucide-react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';

interface DeployCanvasProps {
    shell: Shell;
    teamId: number;
    canAddProjects: boolean;
    serviceTemplates: Array<[string, string]>;
    resourceLogos: Record<string, string>;
    serviceLogos: Record<string, [string, string]>;
}

const palette = [
    { label: 'Projects', icon: FolderKanban, href: '/projects' },
    { label: 'Servers', icon: ServerIcon, href: '/servers' },
    { label: 'Sources', icon: FileCode, href: '/sources' },
    { label: 'Resources', icon: Boxes, href: '/projects' },
    { label: 'Services', icon: Layers, href: '/projects' },
    { label: 'Cloud', icon: Cloud, href: '/servers' },
    { label: 'Domains', icon: Globe, href: '/servers' },
    { label: 'Databases', icon: Database, href: '/projects' },
];

/** The deploy canvas shell of App\Livewire\DeployCanvas: the step palette of the
 *  canvas. The canvas engine itself is a separate client bundle, so this page
 *  leads to the same creation flows from the palette. */
export default function DeployCanvas({ shell, canAddProjects, serviceTemplates }: DeployCanvasProps) {
    return (
        <AppShell shell={shell} title="Deploy canvas">
            <div className="grid min-w-0 gap-4 lg:grid-cols-[16rem_minmax(0,1fr)]">
                <aside className="bg-card rounded-xl border p-3">
                    <div className="mb-2">
                        <h1 className="text-[13px] font-semibold">Steps</h1>
                        <p className="text-muted-foreground text-[11px]">Pick the parts of a deployment</p>
                    </div>
                    <div className="flex flex-col gap-0.5">
                        {palette.map((item) => (
                            <Link
                                key={item.label}
                                href={item.href}
                                className="hover:bg-muted/60 flex items-center gap-2 rounded-lg px-2 py-1.5 text-[12px] font-medium"
                            >
                                <item.icon aria-hidden="true" className="size-3.5" />
                                {item.label}
                            </Link>
                        ))}
                    </div>
                    <h2 className="text-muted-foreground mt-4 mb-1 text-[10px] font-semibold tracking-wide uppercase">
                        One-click services
                    </h2>
                    <div className="flex max-h-72 flex-col gap-0.5 overflow-y-auto">
                        {serviceTemplates.length === 0 ? (
                            <p className="text-muted-foreground px-2 py-1 text-[11px]">No service templates loaded.</p>
                        ) : (
                            serviceTemplates.map(([key, name]) => (
                                <Link
                                    key={key}
                                    href={`/projects?service=${encodeURIComponent(key)}`}
                                    className="hover:bg-muted/60 flex items-center gap-2 rounded-lg px-2 py-1 text-[12px]"
                                >
                                    <Layers aria-hidden="true" className="size-3" />
                                    <span className="truncate">{name}</span>
                                </Link>
                            ))
                        )}
                    </div>
                </aside>

                <section className="bg-card flex min-h-[32rem] flex-col items-center justify-center gap-3 rounded-xl border border-dashed p-8 text-center">
                    <span className="bg-muted text-muted-foreground flex size-10 items-center justify-center rounded-xl border">
                        <Boxes aria-hidden="true" className="size-5" />
                    </span>
                    <h2 className="text-[15px] font-semibold">Start from a project</h2>
                    <p className="text-muted-foreground max-w-sm text-[12px]">
                        Pick a project and an environment, then choose the steps of this deployment. Existing servers,
                        sources and services appear on the canvas.
                    </p>
                    <div className="flex flex-wrap items-center justify-center gap-2">
                        <Link
                            href="/projects"
                            className="bg-primary text-primary-foreground flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-[12px] font-medium"
                        >
                            <FolderKanban aria-hidden="true" className="size-3.5" />
                            Open projects
                        </Link>
                        {canAddProjects ? (
                            <Link
                                href="/projects"
                                className="bg-card flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-[12px] font-medium"
                            >
                                <Plus aria-hidden="true" className="size-3.5" />
                                New project
                            </Link>
                        ) : null}
                    </div>
                </section>
            </div>
        </AppShell>
    );
}
