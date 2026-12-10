import { useForm } from '@inertiajs/react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U15ServerShell from '@/components/server/U15ServerShell';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';

interface SwarmProps {
    shell: Shell;
    server: ServerSummary;
    isSwarmManager: boolean;
    isSwarmWorker: boolean;
    canUseSwarm: boolean;
    canManage: boolean;
}

export default function ServerSwarm({
    shell,
    server,
    isSwarmManager,
    isSwarmWorker,
    canUseSwarm,
    canManage,
}: SwarmProps) {
    const form = useForm({ isSwarmManager, isSwarmWorker });
    const errors = form.errors as Record<string, string | undefined>;

    return (
        <U15ServerShell shell={shell} server={server} active="swarm">
            <div className="border-warning/30 bg-warning/5 rounded-xl border px-4 py-3 text-[12px]">
                Docker Swarm support is deprecated. Coolify keeps it for teams that already run Swarm, and a new team
                cannot enable it.
            </div>
            <SettingsSection
                title="Swarm"
                description="Mark this server as a Swarm manager or worker. Resources use the swarm destinations of the server."
            >
                <form
                    className="flex flex-col gap-4"
                    onSubmit={(event) => {
                        event.preventDefault();
                        form.post(`/server/${server.uuid}/swarm`, { preserveScroll: true });
                    }}
                >
                    <div className="flex flex-col gap-3">
                        <label className="flex items-center gap-2 text-[13px]">
                            <Checkbox
                                checked={form.data.isSwarmManager}
                                disabled={!canManage || !canUseSwarm}
                                onCheckedChange={(checked) => form.setData('isSwarmManager', checked === true)}
                            />
                            This server is a Swarm manager
                        </label>
                        <label className="flex items-center gap-2 text-[13px]">
                            <Checkbox
                                checked={form.data.isSwarmWorker}
                                disabled={!canManage || !canUseSwarm}
                                onCheckedChange={(checked) => form.setData('isSwarmWorker', checked === true)}
                            />
                            This server is a Swarm worker
                        </label>
                    </div>
                    {errors.swarm ? <p className="text-error text-[11px]">{errors.swarm}</p> : null}
                    {canManage && canUseSwarm ? (
                        <div>
                            <Button type="submit" disabled={form.processing}>
                                Save
                            </Button>
                        </div>
                    ) : null}
                </form>
            </SettingsSection>
        </U15ServerShell>
    );
}
