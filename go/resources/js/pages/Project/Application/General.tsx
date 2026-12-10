import { Form } from '@inertiajs/react';
import { useState } from 'react';

import ApplicationShell, { U04Field, U04Section, U04Select, U04Subsection, U04Textarea } from '@/components/application/ApplicationShell';
import type { ApplicationScreen, GeneralOptions, GeneralValues } from '@/components/application/types';
import type { Shell } from '@/components/app-shell/types';
import { Button } from '@/components/ui/button';

interface GeneralProps {
    shell: Shell;
    screen: ApplicationScreen;
    form: GeneralValues;
    options: GeneralOptions;
    canUseBuildServers: boolean;
    hasBuildServers: boolean;
    isSwarm: boolean;
}

const BUILD_PACKS = [
    { value: 'railpack', label: 'Railpack' },
    { value: 'nixpacks', label: 'Nixpacks (deprecated)' },
    { value: 'static', label: 'Static' },
    { value: 'dockerfile', label: 'Dockerfile' },
    { value: 'dockercompose', label: 'Compose' },
];

export default function ApplicationGeneral({ shell, screen, form, options, canUseBuildServers, hasBuildServers, isSwarm }: GeneralProps) {
    const base = `/project/${screen.project.uuid}/environment/${screen.environment.uuid}/application/${screen.application.uuid}`;
    const [buildPack, setBuildPack] = useState(form.buildPack);
    const [siteType, setSiteType] = useState(form.siteType);

    const isDockerImage = options.isDockerImage || buildPack === 'dockerimage';
    const isCompose = buildPack === 'dockercompose';
    const isDockerfile = buildPack === 'dockerfile';
    const isStatic = siteType !== 'dynamic' && buildPack !== 'static';
    const showsStaticSettings = siteType !== 'dynamic' || buildPack === 'static';
    const couldSetBuildCommands = buildPack === 'nixpacks' || buildPack === 'railpack';
    const disabled = !screen.canUpdate;

    return (
        <ApplicationShell screen={screen} active="general">
            <Form action={base} method="post" className="flex flex-col gap-6">
                {({ errors, processing }) => (
                    <>
                        {/* The selects stay hidden for a fixed build pack, but the save posts every column. */}
                        {!options.canChooseBuildPack || isDockerImage ? <input type="hidden" name="build_pack" value={buildPack} /> : null}
                        {couldSetBuildCommands || showsStaticSettings ? null : <input type="hidden" name="site_type" value={siteType} />}
                        {isDockerImage ? <input type="hidden" name="base_directory" value={form.baseDirectory} /> : null}
                        {options.canChooseBuildPack && !isDockerImage && showsStaticSettings ? null : (
                            <input type="hidden" name="static_image" value={form.staticImage} />
                        )}
                        <U04Section
                            title="Application details"
                            description="Name the application and choose the build strategy Coolify deploys it with."
                        >
                            <div className="grid gap-4 sm:grid-cols-2">
                                <U04Field name="name" label="Name" defaultValue={form.name} required disabled={disabled} error={errors.name} />
                                <U04Field
                                    name="description"
                                    label="Description"
                                    defaultValue={form.description}
                                    disabled={disabled}
                                    error={errors.description}
                                />
                            </div>
                        </U04Section>

                        <U04Section
                            title="Access"
                            description="The domains that reach this application. Ports and labels are below."
                        >
                            <div className="flex items-center justify-between gap-3 rounded-lg border px-4 py-3">
                                <div className="min-w-0">
                                    <p className="truncate text-[13px] font-medium">
                                        {screen.application.domains[0] ?? 'No public domain configured'}
                                    </p>
                                    <p className="text-muted-foreground mt-0.5 text-[11px]">
                                        {screen.application.domainCount > 1
                                            ? `+${screen.application.domainCount - 1} more ${screen.application.domainCount - 1 === 1 ? 'domain' : 'domains'}`
                                            : screen.application.domainCount === 0
                                              ? 'Make this application available from a URL on the Domains page'
                                              : 'Manage DNS checks and redirect settings on the Domains page'}
                                    </p>
                                </div>
                                <span className="text-muted-foreground text-[11px]">Domains</span>
                            </div>
                        </U04Section>

                        <U04Section
                            title="Build & deploy"
                            description="How Coolify builds the application, where it pushes the image, and the commands it runs around a deployment."
                        >
                            <div className="flex flex-col gap-5">
                                {options.canChooseBuildPack && !isDockerImage ? (
                                    <div className="grid gap-4 sm:grid-cols-2">
                                        <U04Select
                                            name="build_pack"
                                            label="Build strategy"
                                            defaultValue={form.buildPack}
                                            options={BUILD_PACKS}
                                            disabled={disabled}
                                            error={errors.build_pack}
                                            onChange={setBuildPack}
                                        />
                                        {showsStaticSettings ? (
                                            <U04Select
                                                name="static_image"
                                                label="Web server"
                                                defaultValue={form.staticImage}
                                                options={[
                                                    { value: 'nginx:alpine', label: 'nginx:alpine' },
                                                    { value: 'apache:alpine', label: 'apache:alpine' },
                                                ]}
                                                disabled={disabled}
                                                error={errors.static_image}
                                            />
                                        ) : null}
                                    </div>
                                ) : null}

                                {couldSetBuildCommands || showsStaticSettings ? (
                                    <div className="grid gap-4 sm:grid-cols-2">
                                        <U04Select
                                            name="site_type"
                                            label="Site type"
                                            defaultValue={form.siteType}
                                            options={[
                                                { value: 'dynamic', label: 'Dynamic' },
                                                { value: 'static', label: 'Static' },
                                                { value: 'spa', label: 'SPA (single-page application)' },
                                            ]}
                                            hint="Static serves the build output as files. SPA adds single-page-app routing."
                                            disabled={disabled}
                                            error={errors.site_type}
                                            onChange={(value) => setSiteType(value as GeneralValues['siteType'])}
                                        />
                                    </div>
                                ) : null}

                                {isDockerImage ? (
                                    <p className="text-muted-foreground text-[12px]">
                                        Nothing to build. This application deploys a prebuilt Docker image.
                                    </p>
                                ) : (
                                    <>
                                        <div className="grid gap-4 sm:grid-cols-2">
                                            <U04Field
                                                name="base_directory"
                                                label="Base directory"
                                                defaultValue={form.baseDirectory}
                                                placeholder="/"
                                                required
                                                disabled={disabled}
                                                error={errors.base_directory}
                                            />
                                            {isCompose ? (
                                                <U04Field
                                                    name="docker_compose_location"
                                                    label="Docker Compose location"
                                                    defaultValue={form.dockerComposeLocation || '/docker-compose.yaml'}
                                                    disabled={disabled}
                                                    error={errors.docker_compose_location}
                                                />
                                            ) : null}
                                            {isDockerfile ? (
                                                <U04Field
                                                    name="dockerfile_location"
                                                    label="Dockerfile location"
                                                    defaultValue={form.dockerfileLocation || '/Dockerfile'}
                                                    disabled={disabled}
                                                    error={errors.dockerfile_location}
                                                />
                                            ) : null}
                                            {!isCompose ? (
                                                <U04Field
                                                    name="publish_directory"
                                                    label="Publish directory"
                                                    defaultValue={form.publishDirectory}
                                                    placeholder={showsStaticSettings ? '/dist' : '/'}
                                                    disabled={disabled}
                                                    error={errors.publish_directory}
                                                />
                                            ) : null}
                                        </div>

                                        {options.supportsWatchPaths ? (
                                            <U04Textarea
                                                name="watch_paths"
                                                label="Watch paths"
                                                defaultValue={form.watchPaths}
                                                rows={3}
                                                placeholder="services/api/**"
                                                hint="One pattern per line. Deployments from a webhook only start when a changed file matches."
                                                disabled={disabled}
                                                error={errors.watch_paths}
                                            />
                                        ) : null}

                                        {couldSetBuildCommands ? (
                                            <div className="grid gap-4 sm:grid-cols-3">
                                                <U04Field
                                                    name="install_command"
                                                    label="Install command"
                                                    defaultValue={form.installCommand}
                                                    disabled={disabled}
                                                    error={errors.install_command}
                                                />
                                                <U04Field
                                                    name="build_command"
                                                    label="Build command"
                                                    defaultValue={form.buildCommand}
                                                    disabled={disabled}
                                                    error={errors.build_command}
                                                />
                                                <U04Field
                                                    name="start_command"
                                                    label="Start command"
                                                    defaultValue={form.startCommand}
                                                    disabled={disabled}
                                                    error={errors.start_command}
                                                />
                                            </div>
                                        ) : null}

                                        {isCompose ? (
                                            <div className="grid gap-4 sm:grid-cols-2">
                                                <U04Field
                                                    name="docker_compose_custom_build_command"
                                                    label="Custom build command"
                                                    defaultValue={form.dockerComposeCustomBuildCommand}
                                                    placeholder="docker compose build"
                                                    disabled={disabled}
                                                    error={errors.docker_compose_custom_build_command}
                                                />
                                                <U04Field
                                                    name="docker_compose_custom_start_command"
                                                    label="Custom start command"
                                                    defaultValue={form.dockerComposeCustomStartCommand}
                                                    placeholder="docker compose up -d"
                                                    disabled={disabled}
                                                    error={errors.docker_compose_custom_start_command}
                                                />
                                                <U04Select
                                                    name="is_preserve_repository"
                                                    label="Preserve repository during deployment"
                                                    defaultValue={form.isPreserveRepository ? '1' : '0'}
                                                    options={[
                                                        { value: '1', label: 'Keep the repository in the deployment directory' },
                                                        { value: '0', label: 'Deploy only the Compose files' },
                                                    ]}
                                                    disabled={disabled}
                                                />
                                            </div>
                                        ) : null}

                                        {isDockerfile ? (
                                            <div className="grid gap-4 sm:grid-cols-2">
                                                <U04Field
                                                    name="dockerfile_target_build"
                                                    label="Docker build stage target"
                                                    defaultValue={form.dockerfileTargetBuild}
                                                    hint="Useful for a multi-stage Dockerfile."
                                                    disabled={disabled}
                                                    error={errors.dockerfile_target_build}
                                                />
                                            </div>
                                        ) : null}

                                        {!isCompose ? (
                                            <U04Select
                                                name="is_build_server_enabled"
                                                label="Builder selection"
                                                defaultValue={form.isBuildServerEnabled ? '1' : '0'}
                                                options={[
                                                    { value: '0', label: 'Deployment server' },
                                                    {
                                                        value: '1',
                                                        label: hasBuildServers
                                                            ? 'Available build server (auto-select)'
                                                            : 'No build servers connected',
                                                    },
                                                ]}
                                                hint={
                                                    canUseBuildServers
                                                        ? 'Build on a dedicated build server. Only servers with the role "Builds only" are used.'
                                                        : 'You need team-wide access to use a build server.'
                                                }
                                                disabled={disabled || !canUseBuildServers || !hasBuildServers}
                                                error={errors.is_build_server_enabled}
                                            />
                                        ) : null}
                                    </>
                                )}

                                {showsStaticSettings ? (
                                    <U04Textarea
                                        name="custom_nginx_configuration"
                                        label="Custom Nginx configuration"
                                        defaultValue={form.customNginxConfiguration}
                                        rows={8}
                                        mono
                                        placeholder="Empty uses the default configuration."
                                        disabled={disabled}
                                    />
                                ) : null}

                                {options.hasDockerfile ? (
                                    <U04Textarea
                                        name="dockerfile"
                                        label="Dockerfile"
                                        defaultValue={form.dockerfile}
                                        rows={8}
                                        mono
                                        disabled={disabled}
                                        error={errors.dockerfile}
                                    />
                                ) : null}

                                {!isCompose ? (
                                    <U04Subsection title={isDockerImage ? 'Image' : 'Image registry'}>
                                        <div className="grid gap-4 sm:grid-cols-2">
                                            <U04Field
                                                name="docker_registry_image_name"
                                                label="Image"
                                                defaultValue={form.dockerImageName}
                                                placeholder="ghcr.io/your-org/your-app"
                                                required={isDockerImage}
                                                disabled={disabled}
                                                error={errors.docker_registry_image_name}
                                            />
                                            <U04Field
                                                name="docker_registry_image_tag"
                                                label="Tag"
                                                defaultValue={form.dockerImageTag}
                                                placeholder="latest"
                                                hint="If set, Coolify also tags the built image with this tag."
                                                disabled={disabled}
                                                error={errors.docker_registry_image_tag}
                                            />
                                        </div>
                                    </U04Subsection>
                                ) : null}
                            </div>
                        </U04Section>

                        <U04Section title="Networking" description="The ports the container exposes, host port mappings, and internal network aliases.">
                            <div className="grid gap-4 lg:grid-cols-3">
                                <U04Field
                                    name="ports_exposes"
                                    label="Ports exposes"
                                    defaultValue={form.portsExposes}
                                    placeholder="3000,3001"
                                    hint="A comma-separated list of the ports the application uses."
                                    disabled={disabled}
                                    error={errors.ports_exposes}
                                />
                                {!isSwarm ? (
                                    <>
                                        <U04Field
                                            name="ports_mappings"
                                            label="Port mappings"
                                            defaultValue={form.portsMappings}
                                            placeholder="3000:3000"
                                            hint="host:container. Rolling updates are not supported with a mapped port."
                                            disabled={disabled}
                                            error={errors.ports_mappings}
                                        />
                                        <U04Field
                                            name="custom_network_aliases"
                                            label="Network aliases"
                                            defaultValue={form.customNetworkAliases}
                                            placeholder="api.internal,api.local"
                                            disabled={disabled}
                                            error={errors.custom_network_aliases}
                                        />
                                    </>
                                ) : null}
                            </div>
                        </U04Section>

                        <U04Section title="Container" description="Options applied to the container when it starts.">
                            <U04Field
                                name="custom_docker_run_options"
                                label="Custom Docker options"
                                defaultValue={form.customDockerRunOptions}
                                placeholder="--cap-add SYS_ADMIN --hostname=myapp"
                                disabled={disabled}
                                error={errors.custom_docker_run_options}
                            />
                        </U04Section>

                        <U04Section title="Deployment commands" description="Scripts that run in the container around a deployment.">
                            <div className="grid gap-4 sm:grid-cols-2">
                                <div className="flex flex-col gap-4">
                                    <U04Field
                                        name="pre_deployment_command"
                                        label="Pre-deployment"
                                        defaultValue={form.preDeploymentCommand}
                                        placeholder="php artisan migrate"
                                        disabled={disabled}
                                    />
                                    {isCompose ? (
                                        <U04Field
                                            name="pre_deployment_command_container"
                                            label="Container name"
                                            defaultValue={form.preDeploymentCommandContainer}
                                            disabled={disabled}
                                        />
                                    ) : null}
                                </div>
                                <div className="flex flex-col gap-4">
                                    <U04Field
                                        name="post_deployment_command"
                                        label="Post-deployment"
                                        defaultValue={form.postDeploymentCommand}
                                        placeholder="php artisan migrate"
                                        disabled={disabled}
                                    />
                                    {isCompose ? (
                                        <U04Field
                                            name="post_deployment_command_container"
                                            label="Container name"
                                            defaultValue={form.postDeploymentCommandContainer}
                                            disabled={disabled}
                                        />
                                    ) : null}
                                </div>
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
