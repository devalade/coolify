import { Form } from '@inertiajs/react';
import { useState } from 'react';

import type { Shell } from '@/components/app-shell/types';
import ServiceShell, { ServiceSection } from '@/components/service/ServiceShell';
import type { U08Environment, U08Project, U08Service } from '@/components/service/types';
import { Button } from '@/components/ui/button';
import { Label } from '@/components/ui/label';

interface ComposeProps {
    shell: Shell;
    project: U08Project;
    environment: U08Environment;
    service: U08Service;
    raw: string;
    generated: string;
}

export default function ServiceCompose({ shell, project, environment, service, raw, generated }: ComposeProps) {
    const base = `/project/${project.uuid}/environment/${environment.uuid}/service/${service.uuid}`;
    const [preview, setPreview] = useState(false);

    return (
        <ServiceShell shell={shell} project={project} environment={environment} service={service} active="compose">
            <ServiceSection
                title="Docker Compose"
                description="Volume names are prefixed with the service UUID when you save, so stacks do not collide on a server."
                actions={
                    <>
                        <Button type="button" variant="outline" size="sm" onClick={() => setPreview((value) => !value)}>
                            {preview ? 'Back to source Compose' : 'Preview generated Compose'}
                        </Button>
                        <a href={`${base}/domains`} className="text-muted-foreground text-[12px] hover:underline">
                            Domains
                        </a>
                    </>
                }
            >
                {!service.canUpdate ? (
                    <p className="text-muted-foreground text-[12px]">
                        Your role can view this service but not change its Compose file. Ask a team admin for write
                        access.
                    </p>
                ) : preview ? (
                    <pre className="bg-muted/40 max-h-[36rem] overflow-auto rounded-lg border p-3 font-mono text-[11px] whitespace-pre">
                        {generated || 'The generated Compose file appears after the first save.'}
                    </pre>
                ) : (
                    <Form action={`${base}/compose`} method="post" className="flex flex-col gap-4">
                        {({ processing, errors }) => (
                            <>
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="docker_compose_raw">Compose file</Label>
                                    <textarea
                                        id="docker_compose_raw"
                                        name="docker_compose_raw"
                                        defaultValue={raw}
                                        rows={24}
                                        spellCheck={false}
                                        className="border-input placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-ring/50 flex min-h-[24rem] w-full rounded-md border bg-transparent px-3 py-2 font-mono text-[12px] shadow-xs transition-[color,box-shadow] outline-none focus-visible:ring-[3px]"
                                    />
                                    {errors.docker_compose_raw ? (
                                        <p className="text-destructive text-[11px]">{errors.docker_compose_raw}</p>
                                    ) : null}
                                </div>
                                <div className="flex justify-end">
                                    <Button type="submit" disabled={processing}>
                                        Save changes
                                    </Button>
                                </div>
                            </>
                        )}
                    </Form>
                )}
            </ServiceSection>

            <ServiceSection
                title="Label escaping"
                description="By default, a $ in a label is saved as $$. Turn escaping off to use environment variables inside labels."
            >
                {service.canUpdate ? (
                    <Form
                        action={`${base}/compose/escape`}
                        method="post"
                        className="flex flex-wrap items-center justify-between gap-3"
                    >
                        {({ processing }) => (
                            <>
                                <label htmlFor="escape" className="flex items-center gap-2 text-[13px]">
                                    <input
                                        id="escape"
                                        name="escape"
                                        type="checkbox"
                                        value="true"
                                        defaultChecked={service.isContainerLabelEscapeEnabled}
                                        className="border-input size-3.5 rounded"
                                    />
                                    Escape special characters in labels
                                </label>
                                <Button type="submit" variant="outline" size="sm" disabled={processing}>
                                    Save setting
                                </Button>
                            </>
                        )}
                    </Form>
                ) : (
                    <p className="text-muted-foreground text-[12px]">
                        {service.isContainerLabelEscapeEnabled ? 'Enabled' : 'Disabled'}
                    </p>
                )}
            </ServiceSection>
        </ServiceShell>
    );
}
