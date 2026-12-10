import { Form } from '@inertiajs/react';

import U05Shell, { StatusDot, U05Empty, U05Section } from '@/components/application/U05Shell';
import type { ApplicationScreen, RollbackImage, RollbackView } from '@/components/application/u05-types';
import type { Shell } from '@/components/app-shell/types';
import { Button } from '@/components/ui/button';

interface RollbackProps {
    shell: Shell;
    screen: ApplicationScreen;
    rollback: RollbackView;
}

export default function ApplicationRollback({ screen, rollback }: RollbackProps) {
    const base = `/project/${screen.project.uuid}/environment/${screen.environment.uuid}/application/${screen.application.uuid}`;
    const section = `${base}/rollback`;

    return (
        <U05Shell screen={screen} active="rollback">
            <U05Section
                title="Rollback images"
                description="Keep previously built Docker images available for fast rollbacks. A rollback uses an existing image without rebuilding the application."
            >
                <div className="flex flex-col gap-4">
                    {rollback.loadError ? <p className="text-[12px] text-warning">{rollback.loadError}</p> : null}
                    {rollback.retentionDisabled ? (
                        <p className="border-warning/40 bg-warning/10 rounded-lg border px-3 py-2 text-[12px]">
                            Image retention is disabled at the server level. This setting has no effect until a server administrator enables it.
                        </p>
                    ) : null}
                    <Form action={`${section}/settings`} method="post" className="flex flex-wrap items-end gap-2">
                        {({ errors, processing }) => (
                            <>
                                <div className="flex max-w-48 flex-col gap-1.5">
                                    <label htmlFor="docker_images_to_keep" className="text-[12px] font-medium">
                                        Images to keep
                                    </label>
                                    <input
                                        id="docker_images_to_keep"
                                        name="docker_images_to_keep"
                                        type="number"
                                        min={0}
                                        max={100}
                                        defaultValue={rollback.imagesToKeep}
                                        disabled={!rollback.canUpdate || rollback.retentionDisabled}
                                        aria-invalid={errors.docker_images_to_keep ? true : undefined}
                                        className="border-input bg-background h-8 w-full rounded-lg border px-3 text-[13px] shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px] disabled:cursor-not-allowed disabled:opacity-60"
                                    />
                                    <p className="text-muted-foreground text-[11px]">Set to 0 to keep only the running image.</p>
                                    {errors.docker_images_to_keep ? (
                                        <p className="text-destructive text-[11px]">{errors.docker_images_to_keep}</p>
                                    ) : null}
                                </div>
                                {rollback.canUpdate && !rollback.retentionDisabled ? (
                                    <Button type="submit" size="sm" variant="outline" disabled={processing}>
                                        Save
                                    </Button>
                                ) : null}
                            </>
                        )}
                    </Form>
                </div>
            </U05Section>

            <U05Section title="Available images" description="Built images on the server and recent images in the Docker registry.">
                {rollback.images.length === 0 ? (
                    <U05Empty
                        title="No rollback images"
                        description="No previous application images are stored on this server or in the Docker registry."
                    />
                ) : (
                    <ul className="flex flex-col divide-y">
                        {rollback.images.map((image) => (
                            <RollbackRow key={`${image.source}-${image.tag}`} image={image} section={section} view={rollback} />
                        ))}
                    </ul>
                )}
            </U05Section>
        </U05Shell>
    );
}

function RollbackRow({ image, section, view }: { image: RollbackImage; section: string; view: RollbackView }) {
    return (
        <li className="flex flex-wrap items-center gap-3 py-3 first:pt-0 last:pb-0">
            <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                    <code className="font-mono text-[13px] font-semibold">{image.tag}</code>
                    {image.isCurrent ? <StatusDot status="Running image" type="success" /> : null}
                    {!image.isCurrent && !image.rollbackable ? <StatusDot status="Rollback unavailable" type="neutral" /> : null}
                    {image.source === 'registry' ? <StatusDot status="In registry" type="neutral" /> : null}
                </div>
                <p className="text-muted-foreground mt-1 text-[11px]">
                    {image.source === 'registry' ? 'Deployed' : 'Built'}
                    {image.createdAt ? ` ${image.createdAt}` : ''}
                </p>
            </div>
            {view.canDeploy ? (
                image.isCurrent ? (
                    <Button type="button" size="sm" variant="outline" disabled title="This image is currently running.">
                        Rollback
                    </Button>
                ) : !image.rollbackable ? (
                    <Button type="button" size="sm" variant="outline" disabled title="Only commit and pull-request image tags support rollback.">
                        Rollback
                    </Button>
                ) : (
                    <Form action={`${section}/image`} method="post">
                        {({ processing }) => (
                            <>
                                <input type="hidden" name="tag" value={image.tag} />
                                <Button type="submit" size="sm" disabled={processing}>
                                    Roll back to this image
                                </Button>
                            </>
                        )}
                    </Form>
                )
            ) : null}
        </li>
    );
}
