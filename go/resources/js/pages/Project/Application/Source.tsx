import { Form } from '@inertiajs/react';
import { GitBranch } from 'lucide-react';

import ApplicationShell, { U04Field, U04Section, U04Select } from '@/components/application/ApplicationShell';
import type { ApplicationScreen, GitSourceOption, PrivateKeyOption } from '@/components/application/types';
import type { Shell } from '@/components/app-shell/types';
import { Button } from '@/components/ui/button';

interface SourceProps {
    shell: Shell;
    screen: ApplicationScreen;
    canUseTeamCredentials: boolean;
    isGitBased: boolean;
    privateKeys: PrivateKeyOption[];
    privateKeyName: string;
    gitRepository: string;
    gitBranch: string;
    gitCommitSha: string;
    privateKeyId: number | null;
    showHttps: boolean;
    gitHttpsUsername: string;
    hasGitHttpsPassword: boolean;
    sources: GitSourceOption[];
}

export default function ApplicationSource({
    shell,
    screen,
    privateKeys,
    privateKeyName,
    gitRepository,
    gitBranch,
    gitCommitSha,
    privateKeyId,
    showHttps,
    gitHttpsUsername,
    hasGitHttpsPassword,
    sources,
}: SourceProps) {
    const base = `/project/${screen.project.uuid}/environment/${screen.environment.uuid}/application/${screen.application.uuid}`;
    const disabled = !screen.canUpdate;

    return (
        <ApplicationShell screen={screen} active="source">
            <Form action={`${base}/source`} method="post" className="flex flex-col gap-6">
                {({ errors, processing }) => (
                    <>
                        <U04Section
                            title="Repository"
                            description="The Git repository, branch, and commit that Coolify deploys."
                        >
                            <div className="grid gap-4 sm:grid-cols-2">
                                <U04Field
                                    name="git_repository"
                                    label="Repository"
                                    defaultValue={gitRepository}
                                    placeholder="coollabsio/coolify-example"
                                    required
                                    disabled={disabled}
                                    error={errors.git_repository}
                                />
                                <U04Field
                                    name="git_branch"
                                    label="Branch"
                                    defaultValue={gitBranch}
                                    placeholder="main"
                                    required
                                    disabled={disabled}
                                    error={errors.git_branch}
                                />
                                <U04Field
                                    name="git_commit_sha"
                                    label="Commit SHA"
                                    defaultValue={gitCommitSha}
                                    placeholder="HEAD"
                                    hint="Empty deploys the head of the branch."
                                    disabled={disabled}
                                    error={errors.git_commit_sha}
                                />
                                {privateKeys.length > 0 ? (
                                    <U04Select
                                        name="private_key_id"
                                        label="Deploy key"
                                        defaultValue={privateKeyId ? String(privateKeyId) : ''}
                                        options={[
                                            ...(privateKeyId ? [] : [{ value: '', label: privateKeyName || 'No deploy key' }]),
                                            ...privateKeys.map((key) => ({ value: String(key.id), label: key.name })),
                                        ]}
                                        hint="The SSH key Coolify clones this private repository with."
                                        disabled={disabled}
                                        error={errors.private_key_id}
                                    />
                                ) : null}
                            </div>
                        </U04Section>

                        {showHttps ? (
                            <U04Section
                                title="HTTPS credentials"
                                description="The username and password or token that clone a private repository from a custom Git host. Coolify never shows the saved password."
                            >
                                <div className="grid gap-4 sm:grid-cols-2">
                                    <U04Field
                                        name="git_https_username"
                                        label="Username"
                                        defaultValue={gitHttpsUsername}
                                        hint="Some hosts accept any username with an access token."
                                        disabled={disabled}
                                        error={errors.git_https_username}
                                    />
                                    <U04Field
                                        name="git_https_password"
                                        label="Password or token"
                                        type="password"
                                        placeholder={hasGitHttpsPassword ? 'Saved. Enter a new value to replace it.' : ''}
                                        disabled={disabled}
                                        error={errors.git_https_password}
                                    />
                                </div>
                            </U04Section>
                        ) : null}

                        {screen.canUpdate ? (
                            <div className="flex justify-end">
                                <Button type="submit" disabled={processing}>
                                    Save changes
                                </Button>
                            </div>
                        ) : null}
                    </>
                )}
            </Form>

            {showHttps && hasGitHttpsPassword && screen.canUpdate ? (
                <Form action={`${base}/source/https-credential/delete`} method="post" className="flex justify-end">
                    {({ processing }) => (
                        <Button type="submit" variant="destructive" size="sm" disabled={processing}>
                            Remove HTTPS credentials
                        </Button>
                    )}
                </Form>
            ) : null}

            <U04Section
                title="Git source"
                description="The Git provider App that Coolify clones this repository through."
            >
                <div className="flex flex-col gap-2">
                    {sources.length === 0 ? (
                        <div className="flex items-center gap-3 rounded-lg border px-4 py-3">
                            <span className="bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-lg border">
                                <GitBranch aria-hidden="true" className="size-4" />
                            </span>
                            <div className="min-w-0">
                                <p className="text-[13px] font-semibold">
                                    {privateKeys.length > 0 ? 'Deploy key' : 'No Git source connected'}
                                </p>
                                <p className="text-muted-foreground text-[11px]">
                                    {privateKeys.length > 0
                                        ? `Cloned over SSH with ${privateKeyName || 'the selected key'}.`
                                        : 'Connect a Git source before moving this application to one.'}
                                </p>
                            </div>
                        </div>
                    ) : (
                        sources.map((source) => (
                            <div
                                key={`${source.type}-${source.id}`}
                                aria-current={source.current ? 'true' : undefined}
                                className="flex items-center gap-3 rounded-lg border px-4 py-3"
                            >
                                <span className="bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-lg border">
                                    <GitBranch aria-hidden="true" className="size-4" />
                                </span>
                                <div className="min-w-0 flex-1">
                                    <p className="truncate text-[13px] font-semibold">{source.name}</p>
                                    <p className="text-muted-foreground text-[11px]">
                                        {source.subtitle}
                                        {source.current ? ' · current source' : ''}
                                    </p>
                                </div>
                            </div>
                        ))
                    )}
                </div>
                <p className="text-muted-foreground mt-3 text-[11px]">
                    Switching the Git source of an application arrives with the source screen of the Git provider Apps.
                </p>
            </U04Section>
        </ApplicationShell>
    );
}
