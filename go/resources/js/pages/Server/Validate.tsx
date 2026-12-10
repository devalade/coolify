import { router } from '@inertiajs/react';
import { AlertCircle, CheckCircle2, Circle, Loader2 } from 'lucide-react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import ServerShell from '@/components/server/ServerShell';
import { Button } from '@/components/ui/button';

interface Checkpoint {
    title: string;
    description: string;
    status: 'pending' | 'running' | 'success' | 'error';
}

interface ValidateProps {
    shell: Shell;
    server: ServerSummary;
    canManage: boolean;
    checkpoints: Checkpoint[];
    logs: string;
    validating: boolean;
}

function checkpointIcon(status: Checkpoint['status']) {
    switch (status) {
        case 'success':
            return <CheckCircle2 aria-hidden="true" className="text-success size-4 shrink-0" />;
        case 'running':
            return <Loader2 aria-hidden="true" className="text-info size-4 shrink-0 animate-spin" />;
        case 'error':
            return <AlertCircle aria-hidden="true" className="text-error size-4 shrink-0" />;
        default:
            return <Circle aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />;
    }
}

export default function ServerValidate({ shell, server, canManage, checkpoints, logs, validating }: ValidateProps) {
    const complete = checkpoints.length > 0 && checkpoints.every((checkpoint) => checkpoint.status === 'success');

    return (
        <ServerShell shell={shell} server={server} active="validate">
            <SettingsSection
                title="Validation checkpoints"
                description="Coolify checks the connection, installs the prerequisites and Docker, then the server can host resources."
                actions={
                    canManage ? (
                        <Button
                            size="sm"
                            disabled={validating}
                            onClick={() =>
                                router.post(`/server/${server.uuid}/validate/run`, {}, { preserveScroll: true })
                            }
                        >
                            {server.status === 'Ready' ? 'Revalidate connection' : 'Validate connection'}
                        </Button>
                    ) : null
                }
            >
                {validating ? (
                    <p className="text-muted-foreground mb-3 text-[12px]">Validation is running in the background.</p>
                ) : null}
                <ul className="flex flex-col divide-y" aria-label="Validation checkpoints">
                    {checkpoints.map((checkpoint) => (
                        <li key={checkpoint.title} className="flex items-start gap-3 py-3">
                            {checkpointIcon(checkpoint.status)}
                            <div className="min-w-0">
                                <p className="text-[13px] font-medium">{checkpoint.title}</p>
                                <p className="text-muted-foreground text-[11px]">{checkpoint.description}</p>
                            </div>
                        </li>
                    ))}
                </ul>
                {complete ? (
                    <p className="border-success/30 bg-success/5 mt-4 rounded-lg border px-3 py-2 text-[12px]">
                        Validation complete.
                    </p>
                ) : null}
                {logs ? (
                    <div className="border-error/30 bg-error/5 mt-4 rounded-lg border px-3 py-2 text-[12px]">
                        <p className="font-medium">Validation failed</p>
                        <p className="mt-1 font-mono text-[11px] break-words whitespace-pre-wrap">{logs}</p>
                    </div>
                ) : null}
                <p className="text-muted-foreground mt-4 text-[11px]">
                    Validating installs or updates Docker Engine, Docker Compose, and related configuration. Docker
                    Engine restarts, so running containers may be briefly unreachable.
                </p>
            </SettingsSection>
        </ServerShell>
    );
}
