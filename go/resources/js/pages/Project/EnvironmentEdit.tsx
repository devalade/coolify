import { Form } from '@inertiajs/react';
import { useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { Button } from '@/components/ui/button';

import { U03Card, U03DeleteDialog, U03Field, U03PageHeader } from './parts';
import type { U03EnvironmentDetail, U03ProjectDetail } from './types';

interface EnvironmentEditProps {
    shell: Shell;
    project: U03ProjectDetail;
    environment: U03EnvironmentDetail;
    isEmpty: boolean;
    canDelete: boolean;
    canCreate: boolean;
}

export default function EnvironmentEdit({ shell, project, environment, isEmpty, canDelete }: EnvironmentEditProps) {
    const [deleting, setDeleting] = useState(false);
    const environmentHref = `/project/${project.uuid}/environment/${environment.uuid}`;

    return (
        <AppShell
            shell={shell}
            title="Environment settings"
            breadcrumb={[
                { label: project.name, href: `/project/${project.uuid}` },
                { label: environment.name, href: environmentHref },
            ]}
        >
            <U03PageHeader title={environment.name} summary={`Environment settings in ${project.name}`} />

            <div className="flex flex-col gap-6">
                <U03Card
                    title="Environment details"
                    description={`Name and describe this environment inside ${project.name}.`}
                >
                    <Form action={`${environmentHref}/edit`} method="post" className="flex flex-col gap-4">
                        {({ errors, processing }) => (
                            <>
                                <div className="grid gap-4 sm:grid-cols-2">
                                    <U03Field
                                        name="name"
                                        label="Name"
                                        defaultValue={environment.name}
                                        required
                                        error={errors.name}
                                    />
                                    <U03Field
                                        name="description"
                                        label="Description"
                                        defaultValue={environment.description}
                                        error={errors.description}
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
                        title="Delete environment"
                        description="Remove every resource before permanently deleting this environment."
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
                                        Delete
                                    </Button>
                                }
                                title="Confirm Environment Deletion?"
                                description="This will delete the selected environment."
                                nameLabel="Environment Name"
                                recordName={environment.name}
                                action={`${environmentHref}/delete`}
                            />
                        }
                    >
                        <p className="text-muted-foreground text-[12px]">
                            {isEmpty
                                ? 'The environment holds no resource, so it can be deleted.'
                                : 'Delete every resource of the environment first, then delete the environment.'}
                        </p>
                    </U03Card>
                ) : null}
            </div>
        </AppShell>
    );
}
