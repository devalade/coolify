import { Form } from '@inertiajs/react';

import { U04Field, U04Section, U04Select, U04Toggle } from '@/components/application/ApplicationShell';
import { Button } from '@/components/ui/button';

import type { U12OperationsProps } from './u12-types';

/**
 * The resource operations screen, ported from
 * App\Livewire\Project\Shared\ResourceOperations: clone the resource to a
 * server and an environment, or move it to another environment.
 */
export default function U12OperationsPanel({ base, operations }: { base: string; operations: U12OperationsProps }) {
    const currentEnvironment = operations.environments.find((environment) => environment.current);
    const environmentOptions = operations.environments.map((environment) => ({
        value: environment.uuid,
        label: `${environment.projectName} / ${environment.name}`,
    }));
    const moveOptions = operations.environments
        .filter((environment) => !environment.current)
        .map((environment) => ({ value: environment.uuid, label: `${environment.projectName} / ${environment.name}` }));
    const targetOptions = operations.targets.map((target) => ({
        value: target.networkUuid,
        label: `${target.serverName} (${target.network})`,
    }));

    return (
        <div className="flex flex-col gap-5">
            <U04Section
                title="Clone"
                description={`Copy this ${operations.label} with its settings, variables, and storage to a server and an environment.`}
            >
                {!operations.canClone ? (
                    <p className="text-muted-foreground text-[12px]">
                        You do not have permission to clone this resource.
                    </p>
                ) : targetOptions.length === 0 ? (
                    <p className="text-muted-foreground text-[12px]">No server can take a clone right now.</p>
                ) : (
                    <Form action={`${base}/resource-operations/clone`} method="post" className="flex flex-col gap-4">
                        {({ processing, errors }) => (
                            <>
                                <div className="grid gap-4 md:grid-cols-2">
                                    <U04Select
                                        name="destination_uuid"
                                        label="Server"
                                        defaultValue={targetOptions[0].value}
                                        options={targetOptions}
                                        error={errors.destination_uuid}
                                    />
                                    <U04Select
                                        name="environment_uuid"
                                        label="Environment"
                                        defaultValue={currentEnvironment?.uuid ?? environmentOptions[0]?.value ?? ''}
                                        options={environmentOptions}
                                        error={errors.environment_uuid}
                                    />
                                    <U04Field
                                        name="name"
                                        label="Name of the clone"
                                        placeholder={`clone-of-${operations.name}`}
                                        hint="Leave empty for a generated name."
                                        error={errors.name}
                                    />
                                    <U04Toggle
                                        name="clone_volumes"
                                        label="Copy volume data"
                                        defaultValue={false}
                                        on="Copy the data"
                                        off="Empty volumes"
                                    />
                                </div>
                                <div>
                                    <Button type="submit" disabled={processing}>
                                        Clone {operations.label}
                                    </Button>
                                </div>
                            </>
                        )}
                    </Form>
                )}
            </U04Section>

            <U04Section
                title="Move"
                description={`Move this ${operations.label} to another environment. It keeps its server and data.`}
            >
                {!operations.canMove ? (
                    <p className="text-muted-foreground text-[12px]">
                        You do not have permission to move this resource.
                    </p>
                ) : moveOptions.length === 0 ? (
                    <p className="text-muted-foreground text-[12px]">There is no other environment to move to.</p>
                ) : (
                    <Form
                        action={`${base}/resource-operations/move`}
                        method="post"
                        className="flex flex-wrap items-end gap-3"
                    >
                        {({ processing, errors }) => (
                            <>
                                <div className="min-w-[260px] flex-1">
                                    <U04Select
                                        name="environment_uuid"
                                        label="Environment"
                                        defaultValue={moveOptions[0].value}
                                        options={moveOptions}
                                        error={errors.environment_uuid}
                                    />
                                </div>
                                <Button type="submit" variant="outline" disabled={processing}>
                                    Move {operations.label}
                                </Button>
                            </>
                        )}
                    </Form>
                )}
            </U04Section>
        </div>
    );
}
