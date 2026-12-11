import { Link, router } from '@inertiajs/react';
import {
    AlertTriangle,
    FolderKanban,
    GripVertical,
    LayoutGrid,
    List,
    Plus,
    Server as ServerIcon,
    Settings,
    Star,
} from 'lucide-react';
import { useEffect, useMemo, useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { Sparkline } from '@/components/u01/Sparkline';
import { cn } from '@/lib/utils';

interface Project {
    uuid: string;
    name: string;
    description: string;
    environments: number;
    resourceCount: number;
    href: string;
    firstEnvironment: string;
    canUpdate: boolean;
    canCreate: boolean;
    iconUrl: string | null;
}

interface Server {
    uuid: string;
    name: string;
    description: string;
    status: string;
    statusType: string;
    href: string;
    metricsEnabled: boolean;
}

interface Starred {
    starId: number;
    name: string;
    context: string;
    href: string;
    type: string;
}

interface Invitation {
    uuid: string;
    teamName: string;
    role: string;
    href: string;
}

interface Deployment {
    id: number;
    applicationName: string;
    deploymentUuid: string;
    deploymentUrl: string;
    pullRequestId: number;
    serverName: string;
    status: string;
    statusLabel: string;
    statusType: string;
    spinning: boolean;
    environment: string;
    startedAt: string | null;
    startedForHumans: string;
    finishedAt: string | null;
    finishedForHumans: string;
    blockedByImageScan: boolean;
}

interface Deployments {
    active: Deployment[];
    recent: Deployment[];
}

interface DashboardProps {
    shell: Shell;
    projects: Project[];
    servers: Server[];
    restricted: boolean;
    hasPrivateKey: boolean;
    starred: Starred[];
    invitations: Invitation[];
    securityUpdateNow: string[];
    deployments: Deployments;
    trafficEnabled: boolean;
    canCreateAny: boolean;
}

type SortDirection = 'asc' | 'desc';
type ViewMode = 'grid' | 'table';

const ITEM_LIMIT = 8;

export default function Dashboard({
    shell,
    projects,
    servers,
    restricted,
    hasPrivateKey,
    starred,
    invitations,
    securityUpdateNow,
    deployments,
    trafficEnabled,
    canCreateAny,
}: DashboardProps) {
    const [projectSort, setProjectSort] = useState('name-asc');
    const [serverSort, setServerSort] = useState('name-asc');
    const [projectView, setProjectView] = useState<ViewMode>(() => readView('dashboard_projects'));
    const [serverView, setServerView] = useState<ViewMode>(() => readView('dashboard_servers'));

    const sortedProjects = useMemo(() => sortProjects(projects, projectSort), [projects, projectSort]);
    const sortedServers = useMemo(() => sortServers(servers, serverSort), [servers, serverSort]);

    return (
        <AppShell shell={shell} title="Dashboard">
            <div className="flex min-w-0 flex-col gap-8">
                {invitations.map((invitation) => (
                    <div
                        key={invitation.uuid}
                        role="status"
                        className="bg-card flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3 py-2 text-[13px]"
                    >
                        <span>
                            Team <strong>{invitation.teamName}</strong> invited you as {invitation.role}.
                        </span>
                        <Link href={invitation.href} className="button rounded-md border px-2.5 py-1 text-[12px]">
                            Review invitation
                        </Link>
                    </div>
                ))}

                {restricted ? (
                    <p className="bg-card text-muted-foreground rounded-lg border px-3 py-2 text-[13px]">
                        Your access in this team is limited to some projects. Open a project from your list to see its
                        resources.
                    </p>
                ) : null}

                <SecurityCallout teamId={shell.team.id} uuids={securityUpdateNow} />

                {starred.length > 0 ? <StarredSection initial={starred} /> : null}

                <div className="grid min-w-0 gap-8 xl:grid-cols-[minmax(0,1fr)_24rem] xl:items-start">
                    <div className="flex min-w-0 flex-col gap-8 xl:order-last">
                        {!restricted ? <DeploymentsPanel initial={deployments} /> : null}
                        {!restricted && trafficEnabled ? <TrafficPanel /> : null}
                    </div>

                    <div className="flex min-w-0 flex-col gap-8">
                        <section aria-labelledby="dashboard-projects">
                            <SectionHeading
                                id="dashboard-projects"
                                title="Projects"
                                href={projects.length > ITEM_LIMIT ? '/projects' : undefined}
                                actions={
                                    <>
                                        {canCreateAny ? (
                                            <Link
                                                href="/projects"
                                                title="New project"
                                                aria-label="New project"
                                                className="text-muted-foreground hover:bg-accent hover:text-foreground flex size-5 items-center justify-center rounded-md"
                                            >
                                                <Plus aria-hidden="true" className="size-3" />
                                            </Link>
                                        ) : null}
                                        <ViewToggle
                                            value={projectView}
                                            onChange={(mode) => saveView('dashboard_projects', mode, setProjectView)}
                                        />
                                    </>
                                }
                            />

                            {sortedProjects.length === 0 ? (
                                <Empty text="No projects yet. Create your first deployment workspace." />
                            ) : projectView === 'grid' ? (
                                <div className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
                                    {sortedProjects.slice(0, ITEM_LIMIT).map((project) => (
                                        <article
                                            key={project.uuid}
                                            className="bg-card hover:border-foreground/20 relative flex min-h-28 flex-col rounded-xl border p-3 shadow-sm transition-all hover:-translate-y-px hover:shadow-md"
                                        >
                                            <Link
                                                href={project.href}
                                                aria-label={project.name}
                                                className="absolute inset-0 rounded-xl"
                                            />
                                            <div className="flex min-w-0 items-start gap-3">
                                                <span className="bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center overflow-hidden rounded-lg border">
                                                    {project.iconUrl ? (
                                                        <img src={project.iconUrl} alt="" className="size-full object-cover" />
                                                    ) : (
                                                        <FolderKanban aria-hidden="true" className="size-4" />
                                                    )}
                                                </span>
                                                <div className="min-w-0 flex-1 self-center">
                                                    <h3 className="truncate text-[13px] font-semibold">
                                                        {project.name}
                                                    </h3>
                                                    {project.description ? (
                                                        <p className="text-muted-foreground mt-0.5 truncate text-[11px]">
                                                            {project.description}
                                                        </p>
                                                    ) : null}
                                                </div>
                                            </div>
                                            <p className="text-muted-foreground mt-auto border-t pt-2.5 text-[11px]">
                                                <b>{project.environments}</b>{' '}
                                                {project.environments === 1 ? 'environment' : 'environments'}
                                                <span aria-hidden="true"> &middot; </span>
                                                <b>{project.resourceCount}</b>{' '}
                                                {project.resourceCount === 1 ? 'resource' : 'resources'}
                                            </p>
                                        </article>
                                    ))}
                                </div>
                            ) : (
                                <div className="mt-3 overflow-x-auto rounded-xl border">
                                    <div className="bg-muted/50 grid grid-cols-[minmax(0,1fr)_7rem_5rem] gap-4 border-b px-4 py-2.5 text-[11px] font-medium">
                                        <SortButton
                                            label="Project"
                                            column="name"
                                            current={projectSort}
                                            onSort={setProjectSort}
                                        />
                                        <SortButton
                                            label="Contents"
                                            column="resources"
                                            current={projectSort}
                                            onSort={setProjectSort}
                                        />
                                        <span className="text-right">Actions</span>
                                    </div>
                                    {sortedProjects.slice(0, ITEM_LIMIT).map((project) => (
                                        <div
                                            key={project.uuid}
                                            className="hover:bg-muted/40 relative grid grid-cols-[minmax(0,1fr)_7rem_5rem] items-center gap-4 border-b px-4 py-2.5 text-[12px] last:border-b-0"
                                        >
                                            <Link
                                                href={project.href}
                                                aria-label={project.name}
                                                className="absolute inset-0"
                                            />
                                            <p className="truncate text-[13px] font-semibold">{project.name}</p>
                                            <p className="text-muted-foreground">
                                                {project.environments} env &middot; {project.resourceCount} res
                                            </p>
                                            <div className="relative z-10 flex items-center justify-end">
                                                <Link
                                                    href="/projects"
                                                    title={`Open settings for ${project.name}`}
                                                    aria-label={`Open settings for ${project.name}`}
                                                    className="text-muted-foreground hover:bg-accent flex size-6 items-center justify-center rounded-md"
                                                >
                                                    <Settings aria-hidden="true" className="size-3" />
                                                </Link>
                                            </div>
                                        </div>
                                    ))}
                                </div>
                            )}
                        </section>

                        {!restricted ? (
                            <section aria-labelledby="dashboard-servers">
                                <SectionHeading
                                    id="dashboard-servers"
                                    title="Servers"
                                    href={servers.length > ITEM_LIMIT ? '/servers' : undefined}
                                    actions={
                                        <>
                                            {canCreateAny ? (
                                                <Link
                                                    href="/servers"
                                                    title="New server"
                                                    aria-label="New server"
                                                    className="text-muted-foreground hover:bg-accent hover:text-foreground flex size-5 items-center justify-center rounded-md"
                                                >
                                                    <Plus aria-hidden="true" className="size-3" />
                                                </Link>
                                            ) : null}
                                            <ViewToggle
                                                value={serverView}
                                                onChange={(mode) => saveView('dashboard_servers', mode, setServerView)}
                                            />
                                        </>
                                    }
                                />

                                {sortedServers.length === 0 ? (
                                    hasPrivateKey ? (
                                        <Empty text="No servers yet. Connect infrastructure for your deployments." />
                                    ) : (
                                        <Empty text="Add an SSH private key before connecting your first server." />
                                    )
                                ) : serverView === 'grid' ? (
                                    <div className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
                                        {sortedServers.slice(0, ITEM_LIMIT).map((server) => (
                                            <article
                                                key={server.uuid}
                                                className="bg-card hover:border-foreground/20 relative flex min-h-28 flex-col rounded-xl border p-3 shadow-sm transition-all hover:-translate-y-px hover:shadow-md"
                                            >
                                                <Link
                                                    href={server.href}
                                                    aria-label={`Open ${server.name}`}
                                                    className="absolute inset-0 rounded-xl"
                                                />
                                                {server.metricsEnabled ? <ServerMetrics uuid={server.uuid} /> : null}
                                                <div className="relative z-10 flex min-w-0 items-start gap-3">
                                                    <span className="bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-lg border">
                                                        <ServerIcon aria-hidden="true" className="size-4" />
                                                    </span>
                                                    <div className="min-w-0 flex-1 self-center">
                                                        <h3 className="truncate text-[13px] font-semibold">
                                                            {server.name}
                                                        </h3>
                                                        {server.description ? (
                                                            <p className="text-muted-foreground mt-0.5 truncate text-[11px]">
                                                                {server.description}
                                                            </p>
                                                        ) : null}
                                                    </div>
                                                    {server.statusType !== 'success' ? (
                                                        <span
                                                            title={server.status}
                                                            aria-label={`Server status: ${server.status}`}
                                                        >
                                                            <AlertTriangle
                                                                aria-hidden="true"
                                                                className={cn(
                                                                    'size-4',
                                                                    server.statusType === 'error'
                                                                        ? 'text-red-500'
                                                                        : 'text-orange-500',
                                                                )}
                                                            />
                                                        </span>
                                                    ) : null}
                                                </div>
                                            </article>
                                        ))}
                                    </div>
                                ) : (
                                    <div className="mt-3 overflow-x-auto rounded-xl border">
                                        <div className="bg-muted/50 grid grid-cols-[minmax(0,1fr)_minmax(0,1.2fr)_7rem] gap-4 border-b px-4 py-2.5 text-[11px] font-medium">
                                            <SortButton
                                                label="Server"
                                                column="name"
                                                current={serverSort}
                                                onSort={setServerSort}
                                            />
                                            <p>Description</p>
                                            <SortButton
                                                label="Status"
                                                column="status"
                                                current={serverSort}
                                                onSort={setServerSort}
                                            />
                                        </div>
                                        {sortedServers.slice(0, ITEM_LIMIT).map((server) => (
                                            <Link
                                                key={server.uuid}
                                                href={server.href}
                                                className="hover:bg-muted/40 grid grid-cols-[minmax(0,1fr)_minmax(0,1.2fr)_7rem] items-center gap-4 border-b px-4 py-2.5 text-[12px] last:border-b-0"
                                            >
                                                <p className="truncate text-[13px] font-semibold">{server.name}</p>
                                                <p className="text-muted-foreground truncate">
                                                    {server.description || '-'}
                                                </p>
                                                <p
                                                    className={cn(
                                                        'flex items-center gap-2 text-[11px] font-medium',
                                                        server.statusType === 'success'
                                                            ? 'text-emerald-600'
                                                            : server.statusType === 'warning'
                                                              ? 'text-orange-500'
                                                              : 'text-red-500',
                                                    )}
                                                >
                                                    <span
                                                        aria-hidden="true"
                                                        className={cn(
                                                            'size-2 rounded-full',
                                                            server.statusType === 'success'
                                                                ? 'bg-emerald-500'
                                                                : server.statusType === 'warning'
                                                                  ? 'bg-orange-500'
                                                                  : 'bg-red-500',
                                                        )}
                                                    />
                                                    {server.status}
                                                </p>
                                            </Link>
                                        ))}
                                    </div>
                                )}
                            </section>
                        ) : null}
                    </div>
                </div>
            </div>
        </AppShell>
    );
}

function SectionHeading({
    id,
    title,
    href,
    actions,
}: {
    id: string;
    title: string;
    href?: string;
    actions?: React.ReactNode;
}) {
    return (
        <div className="flex items-center justify-between gap-3">
            <h2 id={id} className="text-[13px] font-semibold">
                {href ? (
                    <Link href={href} className="hover:underline">
                        {title}
                    </Link>
                ) : (
                    title
                )}
            </h2>
            <div className="flex items-center gap-1">{actions}</div>
        </div>
    );
}

function Empty({ text }: { text: string }) {
    return (
        <div className="bg-card mt-3 flex min-h-24 items-center justify-center rounded-xl border border-dashed p-4">
            <p className="text-muted-foreground text-[13px]">{text}</p>
        </div>
    );
}

function ViewToggle({ value, onChange }: { value: ViewMode; onChange: (mode: ViewMode) => void }) {
    const next: ViewMode = value === 'table' ? 'grid' : 'table';
    const label = next === 'grid' ? 'Grid view' : 'Table view';
    const Icon = next === 'grid' ? LayoutGrid : List;

    return (
        <div className="flex items-center gap-1">
            <button
                type="button"
                onClick={() => onChange(next)}
                title={label}
                aria-label={label}
                className="text-muted-foreground hover:bg-accent hover:text-foreground flex size-5 items-center justify-center rounded-md"
            >
                <Icon aria-hidden="true" className="size-3" />
            </button>
            <Link
                href="/dashboard/canvas"
                title="Canvas view (beta): see everything and how it connects"
                className="text-muted-foreground hover:bg-accent hover:text-foreground flex items-center gap-1 rounded-md px-1 text-[11px]"
            >
                Canvas
                <span className="bg-primary text-primary-foreground rounded-full px-1.5 text-[9px] font-semibold">
                    Try it
                </span>
            </Link>
        </div>
    );
}

function SortButton({
    label,
    column,
    current,
    onSort,
}: {
    label: string;
    column: string;
    current: string;
    onSort: (sort: string) => void;
}) {
    const [activeColumn, direction] = current.split('-') as [string, SortDirection];
    const next: SortDirection = activeColumn === column && direction === 'asc' ? 'desc' : 'asc';

    return (
        <button
            type="button"
            onClick={() => onSort(`${column}-${next}`)}
            className="flex items-center gap-1 text-left font-medium"
            aria-label={`Sort by ${label}`}
        >
            {label}
            {activeColumn === column ? <span aria-hidden="true">{direction === 'asc' ? '↑' : '↓'}</span> : null}
        </button>
    );
}

function SecurityCallout({ teamId, uuids }: { teamId: number; uuids: string[] }) {
    const key = `coolify.image-scan.dashboard-update-now-dismissed.${teamId}`;
    const [dismissed, setDismissed] = useState<string[]>(() => {
        try {
            const stored = window.localStorage.getItem(key);
            return stored ? (JSON.parse(stored) as string[]) : [];
        } catch {
            return [];
        }
    });

    const visible = uuids.some((uuid) => !dismissed.includes(uuid));
    if (uuids.length === 0 || !visible) {
        return null;
    }

    const dismiss = () => {
        const merged = [...new Set([...dismissed, ...uuids])].sort();
        window.localStorage.setItem(key, JSON.stringify(merged));
        setDismissed(merged);
    };

    return (
        <div
            role="alert"
            className="flex flex-wrap items-start justify-between gap-3 rounded-lg border border-red-300 bg-red-50 px-3 py-2 text-[13px] text-red-900 dark:border-red-900/50 dark:bg-red-950/30 dark:text-red-200"
        >
            <p className="font-medium">
                {uuids.length === 1
                    ? '1 resource needs a security update now.'
                    : `${uuids.length} resources need a security update now.`}
                <Link href="/vulnerabilities?statuses[]=update_now" className="ml-1 underline underline-offset-2">
                    Review
                </Link>
            </p>
            <button
                type="button"
                onClick={dismiss}
                className="text-[12px] underline"
                aria-label="Dismiss security callout"
            >
                Dismiss
            </button>
        </div>
    );
}

function StarredSection({ initial }: { initial: Starred[] }) {
    const [items, setItems] = useState(initial);
    const [dragged, setDragged] = useState<number | null>(null);

    useEffect(() => {
        setItems(initial);
    }, [initial]);

    const dropOn = (targetId: number) => {
        if (dragged === null || dragged === targetId) {
            return;
        }
        const from = items.findIndex((item) => item.starId === dragged);
        const to = items.findIndex((item) => item.starId === targetId);
        if (from < 0 || to < 0) {
            return;
        }
        const next = [...items];
        const [moved] = next.splice(from, 1);
        next.splice(to, 0, moved);
        setItems(next);
        setDragged(null);
        router.post('/dashboard/stars/order', { starIds: next.map((item) => item.starId) }, { preserveScroll: true });
    };

    return (
        <section aria-labelledby="dashboard-starred">
            <h2 id="dashboard-starred" className="text-[13px] font-semibold">
                Starred
            </h2>
            <div className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
                {items.map((item) => (
                    <article
                        key={item.starId}
                        draggable
                        onDragStart={() => setDragged(item.starId)}
                        onDragOver={(event) => event.preventDefault()}
                        onDrop={() => dropOn(item.starId)}
                        className="bg-card relative flex min-h-16 items-center gap-2 rounded-xl border p-3 shadow-sm"
                    >
                        <span className="text-muted-foreground cursor-grab" title="Drag to change the order">
                            <GripVertical aria-hidden="true" className="size-4" />
                        </span>
                        <Link
                            href={item.href}
                            aria-label={`Open ${item.name}`}
                            className="absolute inset-0 rounded-xl"
                        />
                        <div className="min-w-0 flex-1 pl-1">
                            <h3 className="truncate text-[13px] font-semibold">{item.name}</h3>
                            <p className="text-muted-foreground mt-0.5 truncate text-[11px]">{item.context}</p>
                        </div>
                        <button
                            type="button"
                            title="Remove from the dashboard"
                            aria-label={`Unstar ${item.name}`}
                            onClick={() => {
                                setItems((current) => current.filter((row) => row.starId !== item.starId));
                                router.post(`/dashboard/stars/${item.starId}`, {}, { preserveScroll: true });
                            }}
                            className="relative z-10 text-amber-500"
                        >
                            <Star aria-hidden="true" className="size-4 fill-current" />
                        </button>
                    </article>
                ))}
            </div>
        </section>
    );
}

function DeploymentsPanel({ initial }: { initial: Deployments }) {
    const [deployments, setDeployments] = useState(initial);

    useEffect(() => {
        const refresh = () => {
            void fetch('/dashboard/deployments', { headers: { Accept: 'application/json' } })
                .then(async (response) => (response.ok ? ((await response.json()) as Deployments) : null))
                .then((data) => {
                    if (data) {
                        setDeployments(data);
                    }
                })
                .catch(() => undefined);
        };
        const timer = window.setInterval(refresh, 3000);

        return () => window.clearInterval(timer);
    }, []);

    const active = deployments?.active ?? [];
    const recent = deployments?.recent ?? [];
    if (active.length === 0 && recent.length === 0) {
        return null;
    }

    return (
        <section aria-labelledby="dashboard-deployments">
            <h2 id="dashboard-deployments" className="text-[13px] font-semibold">
                {recent.length > 0 ? 'Recent deployments' : 'Deployments'}
            </h2>
            <div className="mt-3 flex flex-col gap-3">
                {active.length > 0 ? (
                    <DeploymentTable title="Active" helper="Running or queued right now" rows={active} />
                ) : null}
                {recent.length > 0 ? <DeploymentTable title={active.length > 0 ? 'Recent' : ''} rows={recent} /> : null}
            </div>
        </section>
    );
}

function DeploymentTable({ title, helper, rows }: { title: string; helper?: string; rows: Deployment[] }) {
    return (
        <div className="bg-card overflow-hidden rounded-xl border shadow-sm">
            {title ? (
                <div className="border-b px-4 py-2.5">
                    <h3 className="text-[11px] font-medium">{title}</h3>
                    {helper ? <p className="text-muted-foreground mt-0.5 text-[11px]">{helper}</p> : null}
                </div>
            ) : null}
            {rows.map((deployment) => (
                <Link
                    key={deployment.deploymentUuid}
                    href={deployment.deploymentUrl || '/'}
                    className="flex items-center gap-3 border-b px-4 py-2.5 text-[12px] last:border-b-0 hover:bg-muted/40"
                >
                    <div className="min-w-0 flex-1">
                        <p className="truncate text-[13px] font-semibold">
                            {deployment.applicationName || 'Application'}
                        </p>
                        <p className="text-muted-foreground mt-0.5 truncate text-[11px]">
                            {deployment.environment || '-'}
                            {deployment.pullRequestId ? ` · Pull request #${deployment.pullRequestId}` : ''}
                        </p>
                    </div>
                    <span
                        className={cn(
                            'shrink-0 rounded-full px-2 py-0.5 text-[10px] font-medium',
                            deployment.statusType === 'success'
                                ? 'bg-emerald-100 text-emerald-700'
                                : deployment.statusType === 'error'
                                  ? 'bg-red-100 text-red-700'
                                  : deployment.statusType === 'warning'
                                    ? 'bg-amber-100 text-amber-700'
                                    : 'bg-muted text-muted-foreground',
                        )}
                    >
                        {deployment.statusLabel}
                    </span>
                    <span className="text-muted-foreground hidden shrink-0 text-[11px] sm:block">
                        {deployment.finishedForHumans || deployment.startedForHumans}
                    </span>
                </Link>
            ))}
        </div>
    );
}

interface TrafficSummary {
    overview: {
        requests: number;
        uniqueVisitors: number;
        bytesIn: number;
        bytesOut: number;
        s4xx: number;
        s5xx: number;
    } | null;
    latencyApproximate: boolean;
    uniquesApproximate: boolean;
    series: Array<{
        bucket: number;
        requests: number;
        s4xx: number;
        s5xx: number;
        bytesIn: number;
        bytesOut: number;
        uniqueVisitors: number;
    }>;
    servers: number;
}

function TrafficPanel() {
    const [range, setRange] = useState('24h');
    const [data, setData] = useState<TrafficSummary | null>(null);

    useEffect(() => {
        let cancelled = false;
        void fetch(`/dashboard/traffic?range=${range}`, { headers: { Accept: 'application/json' } })
            .then(async (response) => (response.ok ? ((await response.json()) as TrafficSummary) : null))
            .then((summary) => {
                if (!cancelled) {
                    setData(summary);
                }
            })
            .catch(() => undefined);

        return () => {
            cancelled = true;
        };
    }, [range]);

    if (!data?.overview) {
        return null;
    }
    const overview = data.overview;
    const requests = data.series.map((bucket) => bucket.requests);
    const visitors = data.series.map((bucket) => bucket.uniqueVisitors);
    const bandwidth = data.series.map((bucket) => bucket.bytesIn + bucket.bytesOut);
    const errors = data.series.map((bucket) => bucket.s4xx + bucket.s5xx);
    const errorRate =
        overview.requests > 0 ? (((overview.s4xx + overview.s5xx) / overview.requests) * 100).toFixed(2) : '0.00';

    return (
        <section aria-labelledby="dashboard-traffic">
            <div className="mb-3 flex items-end justify-between gap-3">
                <div>
                    <h2 id="dashboard-traffic" className="text-[14px] font-semibold">
                        Traffic analytics
                    </h2>
                    <p className="text-muted-foreground mt-0.5 text-[11px]">
                        Team-wide request volume across servers with traffic analytics enabled
                    </p>
                </div>
                <Link href="/analytics" className="rounded-md border px-2 py-1 text-[12px]">
                    Open analytics
                </Link>
            </div>
            <div className="bg-muted grid grid-cols-2 gap-px overflow-hidden rounded-xl border lg:grid-cols-4">
                <KpiTile label="Requests" value={compact(overview.requests)} spark={requests} />
                <KpiTile
                    label={`Unique visitors${data.uniquesApproximate ? ' ~' : ''}`}
                    value={compact(overview.uniqueVisitors)}
                    spark={visitors}
                    color="#22c55e"
                />
                <KpiTile
                    label="Bandwidth"
                    value={bytes(overview.bytesIn + overview.bytesOut)}
                    spark={bandwidth}
                    color="#a855f7"
                />
                <KpiTile label="Error rate" value={`${errorRate}%`} spark={errors} color="#ef4444" />
            </div>
            <div className="mt-2 flex items-center justify-between">
                <div className="bg-muted inline-flex items-center gap-0.5 rounded-lg p-0.5">
                    {['24h', '7d', '30d'].map((value) => (
                        <button
                            key={value}
                            type="button"
                            onClick={() => setRange(value)}
                            aria-pressed={range === value}
                            className={cn(
                                'rounded px-2 py-0.5 text-[11px] font-medium',
                                range === value ? 'bg-card shadow-sm' : 'text-muted-foreground',
                            )}
                        >
                            {value === '24h' ? '24 hours' : value === '7d' ? '7 days' : '30 days'}
                        </button>
                    ))}
                </div>
            </div>
        </section>
    );
}

function KpiTile({ label, value, spark, color }: { label: string; value: string; spark: number[]; color?: string }) {
    return (
        <div className="bg-card flex flex-col px-4 py-3">
            <span className="text-muted-foreground text-[10px] font-medium tracking-wide uppercase">{label}</span>
            <span className="mt-1 text-xl font-semibold tabular-nums">{value}</span>
            <div className="mt-auto pt-2">
                <Sparkline values={spark} color={color} label={label} />
            </div>
        </div>
    );
}

interface MetricsPayload {
    cpu: Array<{ time: number; value: number }>;
    memory: Array<{ time: number; value: number }>;
}

function ServerMetrics({ uuid }: { uuid: string }) {
    const [data, setData] = useState<MetricsPayload | null>(null);

    useEffect(() => {
        let cancelled = false;
        void fetch(`/dashboard/server-metrics/${uuid}`, { headers: { Accept: 'application/json' } })
            .then(async (response) => (response.ok ? ((await response.json()) as MetricsPayload) : null))
            .then((metrics) => {
                if (!cancelled) {
                    setData(metrics);
                }
            })
            .catch(() => undefined);

        return () => {
            cancelled = true;
        };
    }, [uuid]);

    if (!data || (data.cpu.length === 0 && data.memory.length === 0)) {
        return null;
    }
    const latest = (points: Array<{ value: number }>) => (points.length > 0 ? points[points.length - 1].value : null);
    const cpu = latest(data.cpu);
    const memory = latest(data.memory);

    return (
        <div className="text-muted-foreground mb-2 grid grid-cols-2 gap-x-3 gap-y-1 text-[10px] tabular-nums">
            <UsageBar label="CPU" value={cpu} color="rgb(30,144,255)" />
            <UsageBar label="Mem" value={memory} color="rgb(168,85,247)" />
        </div>
    );
}

function UsageBar({ label, value, color }: { label: string; value: number | null; color: string }) {
    return (
        <div className="flex items-center gap-1.5">
            <span className="w-6 shrink-0">{label}</span>
            <span className="bg-border h-1 min-w-0 flex-1 overflow-hidden rounded-full">
                <span
                    className="block h-full rounded-full"
                    style={{ width: `${Math.min(100, value ?? 0)}%`, background: color }}
                />
            </span>
            <span className="w-7 shrink-0 text-right">{value === null ? '-' : `${Math.round(value)}%`}</span>
        </div>
    );
}

function readView(key: string): ViewMode {
    try {
        return window.localStorage.getItem(`coolify.dashboard.view.${key}`) === 'grid' ? 'grid' : 'table';
    } catch {
        return 'table';
    }
}

function saveView(key: string, mode: ViewMode, set: (mode: ViewMode) => void) {
    window.localStorage.setItem(`coolify.dashboard.view.${key}`, mode);
    set(mode);
}

function sortProjects(projects: Project[], sort: string): Project[] {
    const [column, direction] = sort.split('-') as [string, SortDirection];
    const value = (project: Project): string | number => {
        if (column === 'resources') {
            return project.resourceCount;
        }
        if (column === 'description') {
            return project.description.toLowerCase();
        }
        return project.name.toLowerCase();
    };

    return [...projects].sort(
        (a, b) => compare(value(a), value(b), direction) || compare(a.name.toLowerCase(), b.name.toLowerCase(), 'asc'),
    );
}

function sortServers(servers: Server[], sort: string): Server[] {
    const [column, direction] = sort.split('-') as [string, SortDirection];
    const value = (server: Server): string => {
        if (column === 'description') {
            return server.description.toLowerCase();
        }
        if (column === 'status') {
            return server.status.toLowerCase();
        }
        return server.name.toLowerCase();
    };

    return [...servers].sort(
        (a, b) => compare(value(a), value(b), direction) || compare(a.name.toLowerCase(), b.name.toLowerCase(), 'asc'),
    );
}

function compare(a: string | number, b: string | number, direction: SortDirection): number {
    const result =
        typeof a === 'number' && typeof b === 'number'
            ? a - b
            : String(a).localeCompare(String(b), undefined, { numeric: true, sensitivity: 'base' });

    return direction === 'desc' ? -result : result;
}

function compact(value: number): string {
    if (value < 1000) {
        return String(value);
    }
    const units: Array<[number, string]> = [
        [1_000_000_000, 'B'],
        [1_000_000, 'M'],
        [1000, 'K'],
    ];
    for (const [divisor, suffix] of units) {
        if (value >= divisor) {
            return `${(value / divisor).toFixed(2).replace(/\.?0+$/, '')}${suffix}`;
        }
    }

    return String(value);
}

function bytes(value: number | null): string {
    if (!value) {
        return '0 B';
    }
    const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
    const exponent = Math.min(Math.floor(Math.log(value) / Math.log(1024)), units.length - 1);

    return `${(value / 1024 ** exponent).toFixed(2)} ${units[exponent]}`;
}
