import { Link } from '@inertiajs/react';
import { FolderKanban, Server as ServerIcon } from 'lucide-react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { cn } from '@/lib/utils';

interface Project {
    uuid: string;
    name: string;
    description: string;
    environments: number;
}

interface Server {
    uuid: string;
    name: string;
    description: string;
    status: string;
    statusType: string;
}

interface DashboardProps {
    shell: Shell;
    projects: Project[];
    servers: Server[];
    restricted: boolean;
}

export default function Dashboard({ shell, projects, servers, restricted }: DashboardProps) {
    return (
        <AppShell shell={shell} title="Dashboard">
            <div className="flex flex-col gap-8">
                {restricted ? (
                    <p className="bg-card text-muted-foreground rounded-lg border px-3 py-2 text-[13px]">
                        Your access in this team is limited to some projects. Open a project from your list to see its
                        resources.
                    </p>
                ) : null}
                <section aria-labelledby="dashboard-projects">
                    <h2 id="dashboard-projects" className="text-[13px] font-semibold">
                        Projects
                    </h2>
                    {projects.length === 0 ? (
                        <Empty text="No projects yet. Create your first deployment workspace." />
                    ) : (
                        <div className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-4">
                            {projects.map((project) => (
                                <Link
                                    key={project.uuid}
                                    href={`/project/${project.uuid}`}
                                    aria-label={project.name}
                                    className="bg-card hover:border-foreground/20 flex min-h-28 flex-col rounded-xl border p-3 shadow-sm transition-all hover:-translate-y-px hover:shadow-md"
                                >
                                    <div className="flex min-w-0 items-start gap-3">
                                        <span className="flex size-8 shrink-0 items-center justify-center rounded-lg border bg-muted text-muted-foreground">
                                            <FolderKanban aria-hidden="true" className="size-4" />
                                        </span>
                                        <div className="min-w-0 flex-1 self-center">
                                            <h3 className="truncate text-[13px] font-semibold">{project.name}</h3>
                                            {project.description ? (
                                                <p className="text-muted-foreground mt-0.5 truncate text-[11px]">
                                                    {project.description}
                                                </p>
                                            ) : null}
                                        </div>
                                    </div>
                                    <p className="text-muted-foreground mt-auto border-t pt-2.5 text-[11px]">
                                        {project.environments === 1
                                            ? '1 environment'
                                            : `${project.environments} environments`}
                                    </p>
                                </Link>
                            ))}
                        </div>
                    )}
                </section>

                <section aria-labelledby="dashboard-servers">
                    <h2 id="dashboard-servers" className="text-[13px] font-semibold">
                        Servers
                    </h2>
                    {servers.length === 0 ? (
                        <Empty text="No servers yet. Connect infrastructure for your deployments." />
                    ) : (
                        <div className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-4">
                            {servers.map((server) => (
                                <Link
                                    key={server.uuid}
                                    href={`/server/${server.uuid}`}
                                    aria-label={server.name}
                                    className="bg-card hover:border-foreground/20 flex min-h-28 flex-col rounded-xl border p-3 shadow-sm transition-all hover:-translate-y-px hover:shadow-md"
                                >
                                    <div className="flex min-w-0 items-start gap-3">
                                        <span className="flex size-8 shrink-0 items-center justify-center rounded-lg border bg-muted text-muted-foreground">
                                            <ServerIcon aria-hidden="true" className="size-4" />
                                        </span>
                                        <div className="min-w-0 flex-1 self-center">
                                            <h3 className="truncate text-[13px] font-semibold">{server.name}</h3>
                                            {server.description ? (
                                                <p className="text-muted-foreground mt-0.5 truncate text-[11px]">
                                                    {server.description}
                                                </p>
                                            ) : null}
                                        </div>
                                    </div>
                                    <div className="mt-auto flex items-center justify-between gap-3 border-t pt-2.5">
                                        <p
                                            className={cn(
                                                'text-[11px]',
                                                server.statusType === 'success' ? 'text-success' : 'text-warning',
                                            )}
                                        >
                                            {server.status}
                                        </p>
                                    </div>
                                </Link>
                            ))}
                        </div>
                    )}
                </section>
            </div>
        </AppShell>
    );
}

function Empty({ text }: { text: string }) {
    return (
        <div className="bg-card mt-3 flex min-h-24 items-center justify-center rounded-xl border border-dashed p-4">
            <p className="text-muted-foreground text-[13px]">{text}</p>
        </div>
    );
}
