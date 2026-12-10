import { Form } from '@inertiajs/react';

import { U04Field, U04Section } from '@/components/application/ApplicationShell';
import { Button } from '@/components/ui/button';

import type { U12LimitsProps } from './u12-types';

/**
 * The resource limits screen, ported from
 * App\Livewire\Project\Shared\ResourceLimits. The limits apply on the next
 * deployment or restart.
 */
export default function U12LimitsPanel({ base, limits }: { base: string; limits: U12LimitsProps }) {
    return (
        <Form action={`${base}/resource-limits`} method="post" className="flex flex-col gap-5">
            {({ processing, errors }) => (
                <>
                    <U04Section
                        title="Resource limits"
                        description="Limit what the container may use. Changes apply on the next deployment or restart."
                    >
                        <div className="flex flex-col gap-5">
                            <div className="flex flex-col gap-3">
                                <h3 className="text-[12px] font-semibold">Memory</h3>
                                <div className="grid gap-4 md:grid-cols-3">
                                    <U04Field
                                        name="limits_memory"
                                        label="Maximum memory"
                                        defaultValue={limits.limitsMemory}
                                        hint="256m, 1g. Use 0 for unlimited."
                                        error={errors.limits_memory}
                                        disabled={!limits.canUpdate}
                                    />
                                    <U04Field
                                        name="limits_memory_swap"
                                        label="Maximum swap"
                                        defaultValue={limits.limitsMemorySwap}
                                        hint="Use 0 for unlimited."
                                        error={errors.limits_memory_swap}
                                        disabled={!limits.canUpdate}
                                    />
                                    <U04Field
                                        name="limits_memory_reservation"
                                        label="Soft memory limit"
                                        defaultValue={limits.limitsMemoryReservation}
                                        hint="Memory the container may keep under pressure."
                                        error={errors.limits_memory_reservation}
                                        disabled={!limits.canUpdate}
                                    />
                                </div>
                                <div className="max-w-xs">
                                    <U04Field
                                        name="limits_memory_swappiness"
                                        label="Swappiness"
                                        defaultValue={limits.limitsMemorySwappiness}
                                        hint="0 to 100. Lower swaps less."
                                        error={errors.limits_memory_swappiness}
                                        disabled={!limits.canUpdate}
                                    />
                                </div>
                            </div>
                            <div className="flex flex-col gap-3 border-t pt-5">
                                <h3 className="text-[12px] font-semibold">CPU</h3>
                                <div className="grid gap-4 md:grid-cols-3">
                                    <U04Field
                                        name="limits_cpus"
                                        label="Number of CPUs"
                                        defaultValue={limits.limitsCpus}
                                        hint="0.5, 2. Use 0 for unlimited."
                                        error={errors.limits_cpus}
                                        disabled={!limits.canUpdate}
                                    />
                                    <U04Field
                                        name="limits_cpuset"
                                        label="CPU sets"
                                        defaultValue={limits.limitsCpuset}
                                        placeholder="0-2 or 0,1,3"
                                        hint="Leave empty to use every CPU."
                                        error={errors.limits_cpuset}
                                        disabled={!limits.canUpdate}
                                    />
                                    <U04Field
                                        name="limits_cpu_shares"
                                        label="CPU weight"
                                        defaultValue={limits.limitsCpuShares}
                                        hint="Relative weight, 1024 by default."
                                        error={errors.limits_cpu_shares}
                                        disabled={!limits.canUpdate}
                                    />
                                </div>
                            </div>
                        </div>
                    </U04Section>
                    {limits.canUpdate ? (
                        <div>
                            <Button type="submit" disabled={processing}>
                                Save limits
                            </Button>
                        </div>
                    ) : null}
                </>
            )}
        </Form>
    );
}
