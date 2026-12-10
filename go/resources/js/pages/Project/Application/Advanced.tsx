import { Form } from '@inertiajs/react';
import { useState } from 'react';

import ApplicationShell, { U04Field, U04Section, U04Select, U04Subsection, U04Textarea, U04Toggle } from '@/components/application/ApplicationShell';
import type { AdvancedValues, ApplicationScreen } from '@/components/application/types';
import type { Shell } from '@/components/app-shell/types';
import { Button } from '@/components/ui/button';

interface AdvancedProps {
    shell: Shell;
    screen: ApplicationScreen;
    form: AdvancedValues;
}

export default function ApplicationAdvanced({ shell, screen, form }: AdvancedProps) {
    const base = `/project/${screen.project.uuid}/environment/${screen.environment.uuid}/application/${screen.application.uuid}`;
    const disabled = !screen.canUpdate;
    const [resolverMode, setResolverMode] = useState(form.certificateResolverMode);

    return (
        <ApplicationShell screen={screen} active="advanced">
            <Form action={`${base}/advanced`} method="post" className="flex flex-col gap-6">
                {({ errors, processing }) => (
                    <>
                        <U04Section
                            title="Build & deploy"
                            description="How the build cache, the build arguments, and the deployment queue behave."
                        >
                            <div className="flex flex-col gap-5">
                                <div className="grid gap-4 sm:grid-cols-2">
                                    <U04Toggle
                                        name="disable_build_cache"
                                        label="Build cache"
                                        defaultValue={form.disableBuildCache}
                                        on="Rebuild from scratch every time"
                                        off="Use Docker build cache"
                                        hint="Disabling the cache forces a fresh Docker build on every deployment."
                                        disabled={disabled}
                                    />
                                    <U04Toggle
                                        name="inject_build_args"
                                        label="Build arguments"
                                        defaultValue={form.injectBuildArgs}
                                        on="Inject build args automatically"
                                        off="Managed manually in Dockerfile"
                                        disabled={disabled}
                                    />
                                    <U04Toggle
                                        name="include_source_commit"
                                        label="Source commit availability"
                                        defaultValue={form.includeSourceCommit}
                                        on="Available during build"
                                        off="Runtime only (preserves cache)"
                                        disabled={disabled}
                                    />
                                    <U04Toggle
                                        name="include_network_hosts"
                                        label="Network hosts during build"
                                        defaultValue={form.includeNetworkHosts}
                                        on="Add network containers as hosts"
                                        off="Do not add (preserves cache)"
                                        disabled={disabled}
                                    />
                                </div>

                                <U04Subsection title="Deployment">
                                    <div className="grid gap-4 sm:grid-cols-2">
                                        <U04Toggle
                                            name="is_auto_deploy_enabled"
                                            label="Auto deploy"
                                            defaultValue={form.isAutoDeployEnabled}
                                            on="Deploy on push (webhooks)"
                                            off="Manual deployments only"
                                            disabled={disabled}
                                        />
                                        <U04Toggle
                                            name="is_auto_cancel_queued"
                                            label="Queued webhook deployments"
                                            defaultValue={form.isAutoCancelQueued}
                                            on="Cancel when a newer push arrives"
                                            off="Deploy every push"
                                            disabled={disabled}
                                        />
                                        <U04Toggle
                                            name="is_auto_cancel_building"
                                            label="Building webhook deployments"
                                            defaultValue={form.isAutoCancelBuilding}
                                            on="Stop the build when a newer push arrives"
                                            off="Let the build finish"
                                            disabled={disabled}
                                        />
                                    </div>
                                </U04Subsection>

                                <U04Subsection title="Git">
                                    <div className="grid gap-4 sm:grid-cols-2">
                                        <U04Toggle
                                            name="is_git_submodules_enabled"
                                            label="Submodules"
                                            defaultValue={form.isGitSubmodulesEnabled}
                                            disabled={disabled}
                                        />
                                        <U04Toggle
                                            name="is_git_lfs_enabled"
                                            label="Git LFS"
                                            defaultValue={form.isGitLfsEnabled}
                                            disabled={disabled}
                                        />
                                        <U04Toggle
                                            name="is_git_shallow_clone_enabled"
                                            label="Clone depth"
                                            defaultValue={form.isGitShallowCloneEnabled}
                                            on="Shallow clone (latest commit only)"
                                            off="Full history"
                                            disabled={disabled}
                                        />
                                    </div>
                                </U04Subsection>

                                <U04Subsection title="Docker Compose">
                                    <div className="grid gap-4 sm:grid-cols-2">
                                        <U04Toggle
                                            name="is_raw_compose_deployment"
                                            label="Compose deployment"
                                            defaultValue={form.isRawComposeDeployment}
                                            on="Raw (deploy file as-is)"
                                            off="Managed by Coolify"
                                            disabled={disabled}
                                        />
                                        <U04Toggle
                                            name="is_connect_to_docker_network"
                                            label="Predefined network"
                                            defaultValue={form.isConnectToDockerNetwork}
                                            on="Connect to the predefined Coolify network"
                                            off="Use the stack network only"
                                            disabled={disabled}
                                        />
                                    </div>
                                </U04Subsection>
                            </div>
                        </U04Section>

                        <U04Section title="Container" description="The naming and the lifecycle of the container.">
                            <div className="flex flex-col gap-5">
                                <U04Toggle
                                    name="is_consistent_container_name"
                                    label="Container naming"
                                    defaultValue={form.isConsistentContainerName}
                                    on="Consistent name (no rolling updates)"
                                    off="Generated name (rolling updates)"
                                    disabled={disabled}
                                />
                                <div className="grid gap-4 sm:grid-cols-2">
                                    <U04Field
                                        name="custom_internal_name"
                                        label="Custom container name"
                                        defaultValue={form.customInternalName}
                                        hint="The name of the container inside the Docker network."
                                        disabled={disabled}
                                        error={errors.custom_internal_name}
                                    />
                                    <U04Field
                                        name="custom_container_name_prefix"
                                        label="Container name prefix"
                                        defaultValue={form.customContainerNamePrefix}
                                        hint="Lowercase letters, numbers, and single hyphens."
                                        disabled={disabled}
                                        error={errors.custom_container_name_prefix}
                                    />
                                </div>

                                <U04Subsection title="Operations">
                                    <div className="grid gap-4 sm:grid-cols-3">
                                        <U04Field
                                            name="stop_grace_period"
                                            label="Stop grace period (seconds)"
                                            type="number"
                                            defaultValue={form.stopGracePeriod}
                                            hint="Empty uses the default of 30 seconds."
                                            disabled={disabled}
                                            error={errors.stop_grace_period}
                                        />
                                        <U04Field
                                            name="rolling_update_drain_seconds"
                                            label="Rolling update drain time (seconds)"
                                            type="number"
                                            defaultValue={String(form.rollingUpdateDrainSeconds)}
                                            hint="The wait after a healthy new container before the old one stops."
                                            disabled={disabled}
                                            error={errors.rolling_update_drain_seconds}
                                        />
                                        <U04Field
                                            name="max_restart_count"
                                            label="Max restart count"
                                            type="number"
                                            defaultValue={String(form.maxRestartCount)}
                                            hint="Zero means no limit."
                                            disabled={disabled}
                                            error={errors.max_restart_count}
                                        />
                                    </div>
                                </U04Subsection>

                                <U04Subsection title="Logs">
                                    <U04Toggle
                                        name="is_log_drain_enabled"
                                        label="Log drain"
                                        defaultValue={form.isLogDrainEnabled}
                                        on="Send logs to the log drain endpoint"
                                        off="Disabled"
                                        hint={form.serverSupportsLogDrain ? undefined : 'The server has no log drain configured.'}
                                        disabled={disabled || !form.serverSupportsLogDrain}
                                    />
                                </U04Subsection>

                                <U04Subsection title="GPU">
                                    <div className="grid gap-4 sm:grid-cols-2">
                                        <U04Toggle
                                            name="is_gpu_enabled"
                                            label="GPU access"
                                            defaultValue={form.isGpuEnabled}
                                            disabled={disabled}
                                        />
                                        <U04Field
                                            name="gpu_driver"
                                            label="Driver"
                                            defaultValue={form.gpuDriver}
                                            placeholder="nvidia"
                                            disabled={disabled}
                                            error={errors.gpu_driver}
                                        />
                                        <U04Field
                                            name="gpu_count"
                                            label="Count"
                                            defaultValue={form.gpuCount}
                                            placeholder="all"
                                            hint="A number or all. Do not combine with device IDs."
                                            disabled={disabled}
                                            error={errors.gpu_count}
                                        />
                                        <U04Field
                                            name="gpu_device_ids"
                                            label="Device IDs"
                                            defaultValue={form.gpuDeviceIds}
                                            placeholder="0,1"
                                            disabled={disabled}
                                            error={errors.gpu_device_ids}
                                        />
                                    </div>
                                    <U04Textarea
                                        name="gpu_options"
                                        label="Driver options"
                                        defaultValue={form.gpuOptions}
                                        rows={3}
                                        mono
                                        placeholder="capabilities=compute,utility"
                                        hint="key=value pairs, one per line, or a YAML mapping."
                                        disabled={disabled}
                                        error={errors.gpu_options}
                                    />
                                </U04Subsection>
                            </div>
                        </U04Section>

                        <U04Section title="Proxy" description="How the proxy answers requests for this application.">
                            <div className="flex flex-col gap-4">
                                <div className="grid gap-4 sm:grid-cols-2">
                                    <U04Toggle
                                        name="is_force_https_enabled"
                                        label="HTTPS"
                                        defaultValue={form.isForceHttpsEnabled}
                                        on="Enabled"
                                        off="Disabled"
                                        disabled={disabled}
                                    />
                                    <U04Toggle
                                        name="is_gzip_enabled"
                                        label="Gzip compression"
                                        defaultValue={form.isGzipEnabled}
                                        disabled={disabled}
                                    />
                                    <U04Toggle
                                        name="is_stripprefix_enabled"
                                        label="Path prefixes"
                                        defaultValue={form.isStripprefixEnabled}
                                        on="Strip prefixes"
                                        off="Keep paths as-is"
                                        disabled={disabled}
                                    />
                                    <U04Select
                                        name="certificate_resolver_mode"
                                        label="Certificate resolver"
                                        defaultValue={form.certificateResolverMode}
                                        options={[
                                            { value: 'server', label: `Server setting (${form.serverCertificateResolver})` },
                                            { value: 'none', label: 'None (use your own certificates)' },
                                            { value: 'custom', label: 'Custom resolver' },
                                        ]}
                                        disabled={disabled}
                                        error={errors.certificate_resolver_mode}
                                        onChange={(value) => setResolverMode(value as AdvancedValues['certificateResolverMode'])}
                                    />
                                </div>
                                {resolverMode === 'custom' ? (
                                    <U04Field
                                        name="certificate_resolver_name"
                                        label="Resolver name"
                                        defaultValue={form.certificateResolverName}
                                        placeholder="cloudflare"
                                        disabled={disabled}
                                        error={errors.certificate_resolver_name}
                                    />
                                ) : null}
                                {form.isTraefikProxy ? null : (
                                    <p className="text-muted-foreground text-[11px]">
                                        The certificate resolver is used by the Traefik proxy.
                                    </p>
                                )}
                            </div>
                        </U04Section>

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
        </ApplicationShell>
    );
}
