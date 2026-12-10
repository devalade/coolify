import { Form, usePage } from '@inertiajs/react';
import { Plus, Settings } from 'lucide-react';
import { useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { Button, buttonVariants } from '@/components/ui/button';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';

import { U03EnvironmentTile, U03Field, U03PageHeader } from './parts';
import type { U03EnvironmentCard, U03ProjectDetail } from './types';

interface ProjectShowProps {
    shell: Shell;
    project: U03ProjectDetail;
    canUpdate: boolean;
    canDelete: boolean;
    environments: U03EnvironmentCard[];
}

export default function ProjectShow({ shell, project, canUpdate, environments }: ProjectShowProps) {
    const { errors } = usePage().props;
    const [creating, setCreating] = useState(Boolean(errors?.name));

    return (
        <AppShell
            shell={shell}
            title="Environments"
            breadcrumb={[{ label: project.name, href: `/project/${project.uuid}` }]}
        >
            <U03PageHeader
                title={project.name}
                summary={
                    environments.length === 1
                        ? '1 environment in this project'
                        : `${environments.length} environments in this project`
                }
                actions={
                    <>
                        {canUpdate ? (
                            <a
                                href={`/project/${project.uuid}/edit`}
                                aria-label={`Open settings for ${project.name}`}
                                className={buttonVariants({ variant: 'outline', size: 'sm' })}
                            >
                                <Settings aria-hidden="true" className="size-3.5" />
                                Project settings
                            </a>
                        ) : null}
                        {canUpdate ? (
                            <Button onClick={() => setCreating(true)}>
                                <Plus aria-hidden="true" className="size-3.5" />
                                New environment
                            </Button>
                        ) : null}
                    </>
                }
            />

            {environments.length === 0 ? (
                <div className="bg-card flex min-h-40 flex-col items-center justify-center rounded-xl border border-dashed p-6 text-center">
                    <p className="text-[13px] font-medium">No environments yet</p>
                    <p className="text-muted-foreground mt-1 max-w-md text-[12px]">
                        Add an environment to start organizing this project&apos;s resources.
                    </p>
                </div>
            ) : (
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    {environments.map((environment) => (
                        <U03EnvironmentTile key={environment.uuid} environment={environment} />
                    ))}
                </div>
            )}

            <Dialog open={creating} onOpenChange={setCreating}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>New Environment</DialogTitle>
                        <DialogDescription>
                            An environment groups the resources of one stage, such as staging.
                        </DialogDescription>
                    </DialogHeader>
                    <Form
                        action={`/project/${project.uuid}/environments`}
                        method="post"
                        onSuccess={() => setCreating(false)}
                        onError={() => setCreating(true)}
                        className="flex flex-col gap-4"
                    >
                        {({ errors: formErrors, processing }) => (
                            <>
                                <U03Field
                                    name="name"
                                    label="Name"
                                    placeholder="staging"
                                    required
                                    autoFocus
                                    error={formErrors.name}
                                />
                                {formErrors.name ? (
                                    <p role="alert" className="text-destructive text-[12px]">
                                        {formErrors.name}
                                    </p>
                                ) : null}
                                <DialogFooter>
                                    <Button type="button" variant="outline" onClick={() => setCreating(false)}>
                                        Cancel
                                    </Button>
                                    <Button type="submit" disabled={processing}>
                                        Create environment
                                    </Button>
                                </DialogFooter>
                            </>
                        )}
                    </Form>
                </DialogContent>
            </Dialog>
        </AppShell>
    );
}
