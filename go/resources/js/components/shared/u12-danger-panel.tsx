import { Form } from '@inertiajs/react';
import { useState } from 'react';

import { U04Field, U04Section, U04Toggle } from '@/components/application/ApplicationShell';
import { Button } from '@/components/ui/button';

import type { U12DangerProps } from './u12-types';

/**
 * The danger zone, ported from App\Livewire\Project\Shared\Danger. The delete
 * asks for the resource name and, when the instance requires it, the password.
 */
export default function U12DangerPanel({ base, danger }: { base: string; danger: U12DangerProps }) {
    const [name, setName] = useState('');
    const matches = name.trim() === danger.resourceName;

    return (
        <U04Section
            title="Danger zone"
            description={`Delete this ${danger.resourceLabel}. Containers are stopped and removed on the server.`}
        >
            {!danger.canDelete ? (
                <p className="text-muted-foreground text-[12px]">You do not have permission to delete this resource.</p>
            ) : (
                <Form action={`${base}/danger`} method="post" className="flex flex-col gap-4">
                    {({ processing, errors }) => (
                        <>
                            {danger.serverUnreachable ? (
                                <p className="text-warning text-[12px] leading-5">
                                    The server is not reachable. The record is deleted, but its containers may stay on
                                    the server until you clean them up.
                                </p>
                            ) : null}
                            <div className="grid gap-4 md:grid-cols-2">
                                <U04Toggle
                                    name="delete_volumes"
                                    label="Delete volumes"
                                    defaultValue
                                    on="Yes"
                                    off="No"
                                />
                                <U04Toggle
                                    name="delete_connected_networks"
                                    label="Delete connected networks"
                                    defaultValue
                                    on="Yes"
                                    off="No"
                                />
                                <U04Toggle
                                    name="delete_configurations"
                                    label="Delete configuration files"
                                    defaultValue
                                    on="Yes"
                                    off="No"
                                />
                                <U04Toggle
                                    name="docker_cleanup"
                                    label="Run docker cleanup"
                                    defaultValue
                                    on="Yes"
                                    off="No"
                                />
                            </div>
                            <div className="flex flex-col gap-1.5">
                                <label htmlFor="confirm_name" className="text-[12px] font-medium">
                                    Type <span className="font-mono">{danger.resourceName}</span> to confirm
                                </label>
                                <input
                                    id="confirm_name"
                                    name="confirm_name"
                                    value={name}
                                    onChange={(event) => setName(event.target.value)}
                                    autoComplete="off"
                                    aria-invalid={errors.confirm_name ? true : undefined}
                                    className="border-input bg-background h-8 w-full rounded-lg border px-3 text-[13px] shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]"
                                />
                                {errors.confirm_name ? (
                                    <p className="text-destructive text-[11px]">{errors.confirm_name}</p>
                                ) : null}
                            </div>
                            {danger.needsPassword ? (
                                <U04Field
                                    name="password"
                                    label="Your password"
                                    type="password"
                                    error={errors.password}
                                />
                            ) : null}
                            <div>
                                <Button type="submit" variant="destructive" disabled={processing || !matches}>
                                    Delete {danger.resourceLabel}
                                </Button>
                            </div>
                        </>
                    )}
                </Form>
            )}
        </U04Section>
    );
}
