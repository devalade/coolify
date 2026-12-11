import { Link, router, useForm } from '@inertiajs/react';
import { useEffect } from 'react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection, StatusBadge } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import ServerShell from '@/components/server/ServerShell';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

interface GithubAppView {
    id: number;
    uuid: string;
    name: string;
    organization: string;
    missing: string[];
    permissionsPath: string;
}

interface RunnerConfig {
    githubAppId: number;
    labels: string;
    maxRunners: number;
    dockerMode: string;
    runnerImage: string;
    cpuLimit: string;
    memoryLimit: string;
    capacityWaitTimeout: number;
    idleTimeout: number;
    jobTimeout: number;
    isDedicated: boolean;
    allowPullRequests: boolean;
    enabled: boolean;
}

interface Execution {
    id: number;
    uuid: string;
    status: string;
    statusType: 'success' | 'warning' | 'error' | 'neutral';
    repository: string;
    workflow: string;
    job: string;
    created: string;
    createdHuman: string;
    duration: string;
    conclusion: string;
    errorMessage: string;
    url: string;
    active: boolean;
}

interface GithubRunnersProps {
    shell: Shell;
    server: ServerSummary;
    canManage: boolean;
    canBuild: boolean;
    isBuildServer: boolean;
    apps: GithubAppView[];
    config: RunnerConfig;
    enabled: boolean;
    executions: Execution[];
    sysboxInstalled?: boolean;
    defaultImage: string;
    runLabels: string[];
}

export default function ServerGithubRunners({
    shell,
    server,
    canManage,
    canBuild,
    isBuildServer,
    apps,
    config,
    enabled,
    executions,
    sysboxInstalled,
    defaultImage,
    runLabels,
}: GithubRunnersProps) {
    const form = useForm({
        githubAppId: config.githubAppId,
        labels: config.labels,
        maxRunners: config.maxRunners,
        dockerMode: config.dockerMode,
        runnerImage: config.runnerImage,
        cpuLimit: config.cpuLimit,
        memoryLimit: config.memoryLimit,
        capacityWaitTimeout: config.capacityWaitTimeout,
        idleTimeout: config.idleTimeout,
        jobTimeout: config.jobTimeout,
        isDedicated: config.isDedicated,
        allowPullRequests: config.allowPullRequests,
    });
    const selected = apps.find((app) => app.id === form.data.githubAppId);
    const sysboxMode = form.data.dockerMode === 'sysbox';
    const sysboxChecked = sysboxInstalled !== undefined;

    // The server is asked about Sysbox only while Isolated Docker is chosen.
    useEffect(() => {
        if (sysboxMode && !sysboxChecked) {
            router.reload({ only: ['sysboxInstalled'] });
        }
    }, [sysboxMode, sysboxChecked]);

    const save = () => {
        form.post(`/server/${server.uuid}/github-runners`, { preserveScroll: true });
    };
    const toggle = () => {
        router.post(`/server/${server.uuid}/github-runners/toggle`, {}, { preserveScroll: true });
    };
    const installSysbox = () => {
        router.post(`/server/${server.uuid}/github-runners/sysbox/install`, {}, { preserveScroll: true });
    };

    return (
        <ServerShell shell={shell} server={server} active="github-runners">
            {!canBuild ? (
                <SettingsSection
                    title="GitHub Actions runners"
                    description="Each workflow job runs in a new container that is deleted after the job."
                    actions={
                        <Link className="text-[12px] underline" href={`/server/${server.uuid}`}>
                            General settings
                        </Link>
                    }
                >
                    <p className="text-muted-foreground text-[12px]">
                        GitHub Actions runners need the Builds only or Deployments and builds role. Change the server
                        role in the General settings.
                    </p>
                </SettingsSection>
            ) : apps.length === 0 ? (
                <SettingsSection
                    title="GitHub Actions runners"
                    description="Each workflow job runs in a new container."
                >
                    <p className="text-muted-foreground text-[12px]">
                        Runners are registered at organization level. Add a GitHub App that belongs to an organization
                        under Sources, and select "Run workflow jobs on your servers" when you register it.
                    </p>
                </SettingsSection>
            ) : !enabled ? (
                <SettingsSection
                    title="GitHub Actions runners"
                    description="Each workflow job runs in a new container that is deleted after the job."
                    actions={canManage ? <Button onClick={toggle}>Enable runners</Button> : null}
                >
                    <p className="text-muted-foreground text-[12px]">
                        Enable runners to take GitHub Actions workflow jobs on this server.
                    </p>
                    {!isBuildServer ? (
                        <p className="border-warning/30 bg-warning/5 mt-3 rounded-lg border px-3 py-2 text-[12px]">
                            This server also runs your resources. Workflow jobs use the same CPU, memory, and disk, and
                            a heavy job can slow down or stop your resources. Use a server with the Builds only role for
                            runners when you can.
                        </p>
                    ) : null}
                </SettingsSection>
            ) : (
                <>
                    <SettingsSection
                        title="GitHub Actions runners"
                        description={`Use runs-on: [self-hosted, <your label>] in the workflow. Coolify also registers ${runLabels.join(', ')}.`}
                        actions={
                            canManage ? (
                                <Button variant="outline" size="sm" onClick={toggle}>
                                    Disable runners
                                </Button>
                            ) : null
                        }
                    >
                        {!isBuildServer ? (
                            <p className="border-warning/30 bg-warning/5 mb-4 rounded-lg border px-3 py-2 text-[12px]">
                                Workflow jobs use the same CPU, memory, and disk as the resources on this server. A
                                heavy job can slow down or stop them. Use a server with the Builds only role for runners
                                when you can.
                            </p>
                        ) : null}
                        {form.data.dockerMode === 'dind' ? (
                            <p className="border-warning/30 bg-warning/5 mb-4 rounded-lg border px-3 py-2 text-[12px]">
                                In the privileged Docker mode, a malicious workflow can take control of this server. Use
                                Isolated Docker (Sysbox) or No Docker to keep jobs away from the server.
                            </p>
                        ) : null}
                        {form.data.allowPullRequests ? (
                            <p className="border-warning/30 bg-warning/5 mb-4 rounded-lg border px-3 py-2 text-[12px]">
                                In a public repository, anyone can open a pull request and change its workflow. Turn on
                                approval for fork pull request workflows in the organization's Actions settings on
                                GitHub, and do not use the privileged Docker mode.
                            </p>
                        ) : null}
                        {selected && selected.missing.length > 0 ? (
                            <div className="border-error/30 bg-error/5 mb-4 rounded-lg border px-3 py-2 text-[12px]">
                                <p className="font-medium">The GitHub App is not ready</p>
                                <p className="text-muted-foreground mt-1">
                                    Update the App on GitHub, then click Refetch on the App's Permissions page.
                                </p>
                                <ul className="mt-1 list-disc pl-5">
                                    {selected.missing.map((requirement) => (
                                        <li key={requirement}>{requirement}</li>
                                    ))}
                                </ul>
                                <a
                                    className="mt-2 inline-block underline"
                                    href={selected.permissionsPath}
                                    target="_blank"
                                    rel="noopener noreferrer"
                                >
                                    Open App permissions
                                </a>
                            </div>
                        ) : null}

                        <form
                            className="flex flex-col gap-6"
                            onSubmit={(event) => {
                                event.preventDefault();
                                save();
                            }}
                        >
                            <div className="grid gap-4 lg:grid-cols-2">
                                <div className="flex flex-col gap-2">
                                    <Label>GitHub App</Label>
                                    <Select
                                        value={String(form.data.githubAppId)}
                                        disabled={!canManage}
                                        onValueChange={(value) => form.setData('githubAppId', Number(value))}
                                    >
                                        <SelectTrigger>
                                            <SelectValue placeholder="Select an App" />
                                        </SelectTrigger>
                                        <SelectContent>
                                            {apps.map((app) => (
                                                <SelectItem key={app.id} value={String(app.id)}>
                                                    {app.name} ({app.organization})
                                                </SelectItem>
                                            ))}
                                        </SelectContent>
                                    </Select>
                                    {form.errors.githubAppId ? (
                                        <p className="text-error text-[11px]">{form.errors.githubAppId}</p>
                                    ) : null}
                                </div>
                                <div className="flex flex-col gap-2">
                                    <Label htmlFor="labels">Labels</Label>
                                    <Input
                                        id="labels"
                                        value={form.data.labels}
                                        disabled={!canManage}
                                        placeholder="coolify"
                                        onChange={(event) => form.setData('labels', event.target.value)}
                                    />
                                    {form.errors.labels ? (
                                        <p className="text-error text-[11px]">{form.errors.labels}</p>
                                    ) : null}
                                </div>
                                {isBuildServer ? (
                                    <div className="flex flex-col gap-2">
                                        <Label>Application builds</Label>
                                        <Select
                                            value={form.data.isDedicated ? 'dedicated' : 'also'}
                                            disabled={!canManage}
                                            onValueChange={(value) =>
                                                form.setData('isDedicated', value === 'dedicated')
                                            }
                                        >
                                            <SelectTrigger>
                                                <SelectValue />
                                            </SelectTrigger>
                                            <SelectContent>
                                                <SelectItem value="also">Also build applications</SelectItem>
                                                <SelectItem value="dedicated">Dedicated to runners</SelectItem>
                                            </SelectContent>
                                        </Select>
                                    </div>
                                ) : null}
                                <div className="flex flex-col gap-2">
                                    <Label>Pull request jobs</Label>
                                    <Select
                                        value={form.data.allowPullRequests ? 'allow' : 'refuse'}
                                        disabled={!canManage}
                                        onValueChange={(value) => form.setData('allowPullRequests', value === 'allow')}
                                    >
                                        <SelectTrigger>
                                            <SelectValue />
                                        </SelectTrigger>
                                        <SelectContent>
                                            <SelectItem value="refuse">Refuse pull request jobs</SelectItem>
                                            <SelectItem value="allow">Run pull request jobs</SelectItem>
                                        </SelectContent>
                                    </Select>
                                </div>
                            </div>

                            <div>
                                <h3 className="text-[13px] font-semibold">Resources</h3>
                                <p className="text-muted-foreground text-[11px]">
                                    Limits apply to the runner container and to its Docker sidecar.
                                </p>
                                <div className="mt-4 grid gap-4 lg:grid-cols-3">
                                    <div className="flex flex-col gap-2">
                                        <Label htmlFor="maxRunners">Parallel runners</Label>
                                        <Input
                                            id="maxRunners"
                                            type="number"
                                            min={1}
                                            max={32}
                                            value={String(form.data.maxRunners)}
                                            disabled={!canManage}
                                            onChange={(event) => form.setData('maxRunners', Number(event.target.value))}
                                        />
                                        {form.errors.maxRunners ? (
                                            <p className="text-error text-[11px]">{form.errors.maxRunners}</p>
                                        ) : null}
                                    </div>
                                    <div className="flex flex-col gap-2">
                                        <Label htmlFor="cpuLimit">CPU limit</Label>
                                        <Input
                                            id="cpuLimit"
                                            value={form.data.cpuLimit}
                                            placeholder="2"
                                            disabled={!canManage}
                                            onChange={(event) => form.setData('cpuLimit', event.target.value)}
                                        />
                                        {form.errors.cpuLimit ? (
                                            <p className="text-error text-[11px]">{form.errors.cpuLimit}</p>
                                        ) : null}
                                    </div>
                                    <div className="flex flex-col gap-2">
                                        <Label htmlFor="memoryLimit">Memory limit</Label>
                                        <Input
                                            id="memoryLimit"
                                            value={form.data.memoryLimit}
                                            placeholder="4g"
                                            disabled={!canManage}
                                            onChange={(event) => form.setData('memoryLimit', event.target.value)}
                                        />
                                        {form.errors.memoryLimit ? (
                                            <p className="text-error text-[11px]">{form.errors.memoryLimit}</p>
                                        ) : null}
                                    </div>
                                    <div className="flex flex-col gap-2">
                                        <Label>Docker in jobs</Label>
                                        <Select
                                            value={form.data.dockerMode}
                                            disabled={!canManage}
                                            onValueChange={(value) => value && form.setData('dockerMode', value)}
                                        >
                                            <SelectTrigger>
                                                <SelectValue />
                                            </SelectTrigger>
                                            <SelectContent>
                                                <SelectItem value="dind">
                                                    Docker (privileged, full host access)
                                                </SelectItem>
                                                <SelectItem value="sysbox">Isolated Docker (Sysbox)</SelectItem>
                                                <SelectItem value="none">
                                                    No Docker (isolated, no container actions)
                                                </SelectItem>
                                            </SelectContent>
                                        </Select>
                                        {form.errors.dockerMode ? (
                                            <p className="text-error text-[11px]">{form.errors.dockerMode}</p>
                                        ) : null}
                                    </div>
                                    <div className="flex flex-col gap-2">
                                        <Label htmlFor="runnerImage">Runner image</Label>
                                        <Input
                                            id="runnerImage"
                                            value={form.data.runnerImage}
                                            placeholder={defaultImage}
                                            disabled={!canManage}
                                            onChange={(event) => form.setData('runnerImage', event.target.value)}
                                        />
                                        {form.errors.runnerImage ? (
                                            <p className="text-error text-[11px]">{form.errors.runnerImage}</p>
                                        ) : null}
                                    </div>
                                </div>
                            </div>

                            <div>
                                <h3 className="text-[13px] font-semibold">Timeouts</h3>
                                <p className="text-muted-foreground text-[11px]">All values are in minutes.</p>
                                <div className="mt-4 grid gap-4 lg:grid-cols-3">
                                    <div className="flex flex-col gap-2">
                                        <Label htmlFor="capacityWaitTimeout">Queue wait</Label>
                                        <Input
                                            id="capacityWaitTimeout"
                                            type="number"
                                            min={1}
                                            max={1440}
                                            value={String(form.data.capacityWaitTimeout)}
                                            disabled={!canManage}
                                            onChange={(event) =>
                                                form.setData('capacityWaitTimeout', Number(event.target.value))
                                            }
                                        />
                                        {form.errors.capacityWaitTimeout ? (
                                            <p className="text-error text-[11px]">{form.errors.capacityWaitTimeout}</p>
                                        ) : null}
                                    </div>
                                    <div className="flex flex-col gap-2">
                                        <Label htmlFor="idleTimeout">Idle runner</Label>
                                        <Input
                                            id="idleTimeout"
                                            type="number"
                                            min={1}
                                            max={1440}
                                            value={String(form.data.idleTimeout)}
                                            disabled={!canManage}
                                            onChange={(event) =>
                                                form.setData('idleTimeout', Number(event.target.value))
                                            }
                                        />
                                        {form.errors.idleTimeout ? (
                                            <p className="text-error text-[11px]">{form.errors.idleTimeout}</p>
                                        ) : null}
                                    </div>
                                    <div className="flex flex-col gap-2">
                                        <Label htmlFor="jobTimeout">Job</Label>
                                        <Input
                                            id="jobTimeout"
                                            type="number"
                                            min={1}
                                            max={7200}
                                            value={String(form.data.jobTimeout)}
                                            disabled={!canManage}
                                            onChange={(event) => form.setData('jobTimeout', Number(event.target.value))}
                                        />
                                        {form.errors.jobTimeout ? (
                                            <p className="text-error text-[11px]">{form.errors.jobTimeout}</p>
                                        ) : null}
                                    </div>
                                </div>
                            </div>

                            {form.data.dockerMode === 'sysbox' ? (
                                <div className="rounded-lg border px-3 py-2 text-[12px]">
                                    {!sysboxChecked ? (
                                        <p className="text-muted-foreground">Checking for Sysbox on this server...</p>
                                    ) : sysboxInstalled ? (
                                        <p className="text-success">
                                            Sysbox is installed. Jobs get a private Docker daemon in an unprivileged
                                            container.
                                        </p>
                                    ) : (
                                        <div className="flex flex-wrap items-center justify-between gap-2">
                                            <p className="text-muted-foreground">
                                                Isolated Docker needs the Sysbox runtime on this server.
                                            </p>
                                            {canManage ? (
                                                <Button
                                                    size="sm"
                                                    type="button"
                                                    variant="outline"
                                                    onClick={installSysbox}
                                                >
                                                    Install Sysbox
                                                </Button>
                                            ) : null}
                                        </div>
                                    )}
                                </div>
                            ) : null}

                            {canManage ? (
                                <div>
                                    <Button type="submit" disabled={form.processing}>
                                        Save
                                    </Button>
                                </div>
                            ) : null}
                        </form>
                    </SettingsSection>

                    <SettingsSection
                        title="Recent runners"
                        description="Queued jobs, active runners, and their results."
                    >
                        {executions.length === 0 ? (
                            <p className="text-muted-foreground text-[12px]">
                                Workflow jobs that ask for this server's labels appear here.
                            </p>
                        ) : (
                            <div className="flex flex-col">
                                {executions.map((execution) => (
                                    <div
                                        key={execution.uuid}
                                        className="flex flex-wrap items-center gap-3 border-b py-3 last:border-b-0"
                                    >
                                        <StatusBadge
                                            status={execution.status}
                                            type={execution.statusType === 'neutral' ? 'warning' : execution.statusType}
                                        />
                                        <div className="min-w-0 flex-1">
                                            <p className="truncate text-[13px] font-medium">
                                                {execution.repository || 'Unknown repository'}
                                                {execution.workflow || execution.job ? (
                                                    <span className="text-muted-foreground font-normal">
                                                        {' '}
                                                        ·{' '}
                                                        {[execution.workflow, execution.job]
                                                            .filter(Boolean)
                                                            .join(' / ')}
                                                    </span>
                                                ) : null}
                                            </p>
                                            <p className="text-muted-foreground truncate text-[11px]">
                                                {[
                                                    execution.createdHuman,
                                                    execution.duration,
                                                    execution.conclusion,
                                                    execution.errorMessage,
                                                ]
                                                    .filter(Boolean)
                                                    .join(' · ')}
                                            </p>
                                        </div>
                                        <div className="flex shrink-0 items-center gap-2">
                                            {execution.url ? (
                                                <a
                                                    className="text-[12px] underline"
                                                    href={execution.url}
                                                    target="_blank"
                                                    rel="noopener noreferrer"
                                                >
                                                    Open
                                                </a>
                                            ) : null}
                                            {canManage && execution.active ? (
                                                <Button
                                                    size="sm"
                                                    variant="outline"
                                                    onClick={() =>
                                                        router.post(
                                                            `/server/${server.uuid}/github-runners/executions/${execution.id}/cancel`,
                                                            {},
                                                            { preserveScroll: true },
                                                        )
                                                    }
                                                >
                                                    Cancel
                                                </Button>
                                            ) : null}
                                        </div>
                                    </div>
                                ))}
                            </div>
                        )}
                    </SettingsSection>
                </>
            )}
        </ServerShell>
    );
}
