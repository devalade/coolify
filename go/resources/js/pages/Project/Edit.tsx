import { Form } from '@inertiajs/react';
import { FolderKanban } from 'lucide-react';
import { useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { Button } from '@/components/ui/button';

import { U03Card, U03DeleteDialog, U03Field, U03PageHeader } from './parts';
import type { U03ProjectDetail } from './types';

interface ProjectEditProps {
    shell: Shell;
    project: U03ProjectDetail;
    iconUrl: string | null;
    canDelete: boolean;
    isEmpty: boolean;
}

export default function ProjectEdit({ shell, project, iconUrl, canDelete, isEmpty }: ProjectEditProps) {
    const [deleting, setDeleting] = useState(false);

    return (
        <AppShell
            shell={shell}
            title="Project settings"
            breadcrumb={[{ label: project.name, href: `/project/${project.uuid}` }]}
        >
            <U03PageHeader title={project.name} summary="Project settings" />

            <div className="flex flex-col gap-6">
                <U03Card title="Project details" description="Name and description shown across the dashboard.">
                    <div className="mb-4 flex items-center gap-4">
                        <span className="bg-muted text-muted-foreground flex size-16 shrink-0 items-center justify-center overflow-hidden rounded-xl">
                            {iconUrl ? (
                                <img src={iconUrl} alt={`${project.name} icon`} className="size-full object-cover" />
                            ) : (
                                <FolderKanban aria-hidden="true" className="size-6" />
                            )}
                        </span>
                    </div>
                    <Form action={`/project/${project.uuid}/edit`} method="post" className="flex flex-col gap-4">
                        {({ errors: formErrors, processing }) => (
                            <>
                                <div className="grid gap-4 sm:grid-cols-2">
                                    <U03Field
                                        name="name"
                                        label="Name"
                                        defaultValue={project.name}
                                        required
                                        error={formErrors.name}
                                    />
                                    <U03Field
                                        name="description"
                                        label="Description"
                                        defaultValue={project.description}
                                        error={formErrors.description}
                                    />
                                </div>
                                <div className="flex justify-end border-t pt-4">
                                    <Button type="submit" disabled={processing}>
                                        Save changes
                                    </Button>
                                </div>
                            </>
                        )}
                    </Form>
                </U03Card>

                {canDelete ? (
                    <U03Card
                        title="Delete project"
                        description="Empty the project before permanently deleting it."
                        actions={
                            <U03DeleteDialog
                                open={deleting}
                                onOpenChange={setDeleting}
                                trigger={
                                    <Button
                                        variant="destructive"
                                        size="sm"
                                        onClick={() => setDeleting(true)}
                                        disabled={!isEmpty}
                                    >
                                        Delete Project
                                    </Button>
                                }
                                title="Confirm Project Deletion?"
                                description="All environments inside the project will be deleted as well."
                                nameLabel="Project Name"
                                recordName={project.name}
                                action={`/project/${project.uuid}/delete`}
                            />
                        }
                    >
                        <p className="text-muted-foreground text-[12px]">
                            {isEmpty
                                ? 'The project holds no resource, so it can be deleted.'
                                : 'Delete every resource of the project first, then delete the project.'}
                        </p>
                    </U03Card>
                ) : null}
            </div>
        </AppShell>
    );
}
