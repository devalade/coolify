import { Form, Link } from '@inertiajs/react';
import { ExternalLink, Trash2 } from 'lucide-react';

import U05Shell, { StatusDot, U05Empty, U05Section } from '@/components/application/U05Shell';
import type { ApplicationScreen, PreviewRow, PreviewsView, PreviewSettings } from '@/components/application/u05-types';
import type { Shell } from '@/components/app-shell/types';
import { Button } from '@/components/ui/button';

interface PreviewsProps {
    shell: Shell;
    screen: ApplicationScreen;
    previews: PreviewsView;
    settings: PreviewSettings;
}

export default function ApplicationPreviews({ screen, previews, settings }: PreviewsProps) {
    const base = `/project/${screen.project.uuid}/environment/${screen.environment.uuid}/application/${screen.application.uuid}`;
    const section = `${base}/preview-deployments`;

    return (
        <U05Shell screen={screen} active="previews">
            {previews.isGitBased ? (
                <U05Section
                    title="Preview settings"
                    description="Automatic pull request deployments and who can trigger them."
                    actions={
                        previews.canUpdate ? (
                            <Form action={`${section}/toggle`} method="post">
                                {({ processing }) => (
                                    <Button
                                        type="submit"
                                        size="sm"
                                        variant={settings.isPreviewDeploymentsEnabled ? 'outline' : 'default'}
                                        disabled={processing}
                                    >
                                        {settings.isPreviewDeploymentsEnabled ? 'Disable preview deployments' : 'Enable preview deployments'}
                                    </Button>
                                )}
                            </Form>
                        ) : null
                    }
                >
                    <div className="flex flex-col gap-2">
                        <span className="text-[12px] font-medium">PR deployment access</span>
                        <div className="flex flex-wrap gap-2">
                            {[
                                { value: '0', label: 'Repository members only' },
                                { value: '1', label: 'Public (fork PRs allowed)' },
                            ].map((option) => {
                                const selected = (settings.isPrDeploymentsPublic ? '1' : '0') === option.value;
                                const disabled = !previews.canUpdate || !settings.isPreviewDeploymentsEnabled;

                                return (
                                    <Form key={option.value} action={`${section}/settings`} method="post">
                                        {({ processing }) => (
                                            <>
                                                <input
                                                    type="hidden"
                                                    name="is_preview_deployments_enabled"
                                                    value={settings.isPreviewDeploymentsEnabled ? '1' : '0'}
                                                />
                                                <input type="hidden" name="is_pr_deployments_public_enabled" value={option.value} />
                                                <Button type="submit" size="sm" variant={selected ? 'default' : 'outline'} disabled={disabled || processing}>
                                                    {option.label}
                                                </Button>
                                            </>
                                        )}
                                    </Form>
                                );
                            })}
                        </div>
                        <p className="text-muted-foreground text-[11px]">
                            When public, anyone can trigger PR deployments. Otherwise only PRs from branches in the same repository deploy, and fork PRs
                            are blocked.
                        </p>
                    </div>
                </U05Section>
            ) : null}

            <U05Section
                title="Preview URL template"
                description="Define how Coolify generates domains for pull request deployments."
                actions={
                    previews.canUpdate ? (
                        <Form action={`${section}/template/reset`} method="post">
                            {({ processing }) => (
                                <Button type="submit" size="sm" variant="outline" disabled={processing}>
                                    Reset template
                                </Button>
                            )}
                        </Form>
                    ) : null
                }
            >
                <Form action={`${section}/template`} method="post" className="flex flex-col gap-3">
                    {({ errors, processing }) => (
                        <>
                            <div className="flex flex-col gap-1.5">
                                <label htmlFor="preview_url_template" className="text-[12px] font-medium">
                                    URL template
                                </label>
                                <input
                                    id="preview_url_template"
                                    name="preview_url_template"
                                    defaultValue={previews.previewTemplate}
                                    disabled={!previews.canUpdate}
                                    aria-invalid={errors.preview_url_template ? true : undefined}
                                    className="border-input bg-background h-8 w-full rounded-lg border px-3 text-[13px] shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px] disabled:cursor-not-allowed disabled:opacity-60"
                                />
                                <p className="text-muted-foreground text-[11px]">
                                    Use <code>{'{{random}}'}</code> for a random subdomain, <code>{'{{pr_id}}'}</code> for the pull request number, or{' '}
                                    <code>{'{{domain}}'}</code> for the application domain.
                                </p>
                                {errors.preview_url_template ? <p className="text-destructive text-[11px]">{errors.preview_url_template}</p> : null}
                            </div>
                            {previews.generatedTemplate ? (
                                <div className="bg-muted/40 flex items-center justify-between gap-3 rounded-lg px-3 py-2.5">
                                    <span className="text-muted-foreground text-[12px]">Generated pattern</span>
                                    <code className="font-mono text-[11px] break-all">{previews.generatedTemplate}</code>
                                </div>
                            ) : null}
                            {previews.canUpdate ? (
                                <Button type="submit" size="sm" className="self-start" disabled={processing}>
                                    Save template
                                </Button>
                            ) : null}
                        </>
                    )}
                </Form>
            </U05Section>

            {previews.isDockerImage ? (
                <U05Section title="Manual preview" description="Deploy a preview directly from a Docker image tag.">
                    <Form action={`${section}/manual`} method="post" className="grid gap-4 md:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] md:items-end">
                        {({ errors, processing }) => (
                            <>
                                <div className="flex flex-col gap-1.5">
                                    <label htmlFor="manual_pull_request_id" className="text-[12px] font-medium">
                                        Preview ID
                                    </label>
                                    <input
                                        id="manual_pull_request_id"
                                        name="pull_request_id"
                                        type="number"
                                        min={1}
                                        className="border-input bg-background h-8 w-full rounded-lg border px-3 text-[13px] shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]"
                                    />
                                    <p className="text-muted-foreground text-[11px]">A positive whole number, for example 1234.</p>
                                </div>
                                <div className="flex flex-col gap-1.5">
                                    <label htmlFor="manual_docker_tag" className="text-[12px] font-medium">
                                        Docker tag
                                    </label>
                                    <input
                                        id="manual_docker_tag"
                                        name="docker_registry_image_tag"
                                        aria-invalid={errors.docker_registry_image_tag ? true : undefined}
                                        className="border-input bg-background h-8 w-full rounded-lg border px-3 text-[13px] shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]"
                                    />
                                    <p className="text-muted-foreground text-[11px]">For example, pr_1234.</p>
                                    {errors.docker_registry_image_tag ? (
                                        <p className="text-destructive text-[11px]">{errors.docker_registry_image_tag}</p>
                                    ) : null}
                                </div>
                                {previews.canDeploy ? (
                                    <Button type="submit" size="sm" disabled={processing}>
                                        Deploy preview
                                    </Button>
                                ) : null}
                            </>
                        )}
                    </Form>
                </U05Section>
            ) : null}

            {previews.hasAdditionalServer ? (
                <p className="bg-muted/40 rounded-lg px-3 py-2 text-[12px]">
                    Preview deployments run on {previews.serverName || 'the application server'}.
                </p>
            ) : null}

            <U05Section
                title="Preview deployments"
                description="Manage the domains, deployments, logs, and lifecycle actions of the configured previews."
            >
                {previews.previews.length === 0 ? (
                    <U05Empty
                        title="No preview deployments"
                        description="Configure a pull request or manual preview to create an isolated deployment."
                    />
                ) : (
                    <ul className="flex flex-col divide-y">
                        {previews.previews.map((preview) => (
                            <PreviewItem key={preview.id} preview={preview} section={section} view={previews} />
                        ))}
                    </ul>
                )}
            </U05Section>
        </U05Shell>
    );
}

function PreviewItem({ preview, section, view }: { preview: PreviewRow; section: string; view: PreviewsView }) {
    const root = `${section}/${preview.pullRequestId}`;

    return (
        <li className="flex flex-col gap-3 py-4 first:pt-0 last:pb-0">
            <div className="flex flex-wrap items-start justify-between gap-3">
                <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                        <span className="bg-muted text-muted-foreground inline-flex size-7 items-center justify-center rounded-lg font-mono text-[11px] font-semibold">
                            #{preview.pullRequestId}
                        </span>
                        <h3 className="text-[13px] font-semibold">Preview #{preview.pullRequestId}</h3>
                        <StatusDot status={preview.statusLabel} type={preview.statusType} />
                    </div>
                    {preview.domains.length > 0 ? (
                        <p className="text-muted-foreground mt-1 truncate text-[12px]">{preview.domains.join(', ')}</p>
                    ) : null}
                </div>
                <div className="flex flex-wrap items-center gap-2">
                    {!preview.isStopped && preview.domains.length > 0 ? (
                        <a
                            href={preview.domains[0]}
                            target="_blank"
                            rel="noopener noreferrer"
                            className="text-muted-foreground hover:text-foreground inline-flex items-center gap-1 text-[12px]"
                        >
                            <ExternalLink aria-hidden="true" className="size-3.5" />
                            Open preview
                        </a>
                    ) : null}
                    {preview.pullRequestUrl.startsWith('http') ? (
                        <a
                            href={preview.pullRequestUrl}
                            target="_blank"
                            rel="noopener noreferrer"
                            className="text-muted-foreground hover:text-foreground inline-flex items-center gap-1 text-[12px]"
                        >
                            <ExternalLink aria-hidden="true" className="size-3.5" />
                            Open pull request
                        </a>
                    ) : null}
                    <Link href={preview.deploymentsHref} className="text-[12px] underline underline-offset-2">
                        Deployment logs
                    </Link>
                </div>
            </div>

            <div className="flex flex-wrap items-center gap-2">
                {view.canDeploy ? (
                    <>
                        <Form action={`${root}/deploy`} method="post">
                            {({ processing }) => (
                                <>
                                    <input type="hidden" name="force_rebuild" value="0" />
                                    <Button type="submit" size="sm" variant="outline" disabled={processing}>
                                        {preview.isStopped ? 'Deploy' : 'Redeploy'}
                                    </Button>
                                </>
                            )}
                        </Form>
                        <Form action={`${root}/deploy`} method="post">
                            {({ processing }) => (
                                <>
                                    <input type="hidden" name="force_rebuild" value="1" />
                                    <Button type="submit" size="sm" variant="outline" disabled={processing}>
                                        {preview.isStopped ? 'Deploy (without cache)' : 'Redeploy (without cache)'}
                                    </Button>
                                </>
                            )}
                        </Form>
                        {!preview.isStopped ? (
                            <Form action={`${root}/stop`} method="post">
                                {({ processing }) => (
                                    <Button type="submit" size="sm" variant="destructive" disabled={processing}>
                                        Stop
                                    </Button>
                                )}
                            </Form>
                        ) : null}
                    </>
                ) : null}
                {view.canDelete ? (
                    <Form action={`${root}/delete`} method="post">
                        {({ processing }) => (
                            <Button type="submit" size="sm" variant="ghost" disabled={processing}>
                                <Trash2 aria-hidden="true" />
                                Delete
                            </Button>
                        )}
                    </Form>
                ) : null}
            </div>

            {preview.dockerTagEditable ? (
                <Form action={`${root}/tag`} method="post" className="flex flex-wrap items-end gap-2">
                    {({ processing }) => (
                        <>
                            <div className="flex min-w-56 flex-1 flex-col gap-1.5">
                                <label htmlFor={`preview-tag-${preview.id}`} className="text-[12px] font-medium">
                                    Docker tag
                                </label>
                                <input
                                    id={`preview-tag-${preview.id}`}
                                    name="docker_registry_image_tag"
                                    defaultValue={preview.dockerTag}
                                    className="border-input bg-background h-8 w-full rounded-lg border px-3 font-mono text-[12px] shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]"
                                />
                            </div>
                            <Button type="submit" size="sm" variant="outline" disabled={processing}>
                                Save tag
                            </Button>
                        </>
                    )}
                </Form>
            ) : null}
        </li>
    );
}
