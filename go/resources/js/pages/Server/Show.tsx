import { Link, router } from '@inertiajs/react';
import { FileLock2, KeyRound } from 'lucide-react';
import { useEffect, useState } from 'react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection, StatusBadge } from '@/components/server/ServerShell';
import ServerShell from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import { ValidationDialog, type ValidationState } from '@/components/server/ValidationDialog';
import { Button, buttonVariants } from '@/components/ui/button';

interface ShowProps {
    shell: Shell;
    server: ServerSummary;
    canManage: boolean;
    validation: ValidationState;
}

const pollInterval = 2000;

export default function ServerShow({ shell, server, canManage, validation }: ShowProps) {
    const [open, setOpen] = useState(validation.running);
    const [asking, setAsking] = useState(false);

    useEffect(() => {
        if (!validation.running) {
            return undefined;
        }
        const timer = setInterval(() => {
            router.reload({ only: ['server', 'validation'] });
        }, pollInterval);

        return () => {
            clearInterval(timer);
        };
    }, [validation.running]);

    const start = () => {
        setAsking(false);
        setOpen(true);
        router.post(`/server/${server.uuid}/validate`, {}, { preserveScroll: true, preserveState: true });
    };

    const openDialog = () => {
        if (server.isFunctional && !validation.running) {
            setAsking(true);
            setOpen(true);

            return;
        }
        start();
    };

    return (
        <ServerShell
            shell={shell}
            server={server}
            active="general"
            actions={
                canManage && server.canValidate ? (
                    <Button onClick={openDialog}>
                        {server.status === 'Ready' ? 'Revalidate connection' : 'Validate connection'}
                    </Button>
                ) : null
            }
        >
            <SettingsSection
                title="Connection"
                description="The SSH details that Coolify uses to reach this server."
            >
                <dl className="grid gap-4 text-[13px] sm:grid-cols-2">
                    <div>
                        <dt className="text-muted-foreground text-[11px] font-medium">IP address or domain</dt>
                        <dd className="mt-0.5 font-mono">{server.ip}</dd>
                    </div>
                    <div>
                        <dt className="text-muted-foreground text-[11px] font-medium">Port</dt>
                        <dd className="mt-0.5 font-mono">{server.port}</dd>
                    </div>
                    <div>
                        <dt className="text-muted-foreground text-[11px] font-medium">User</dt>
                        <dd className="mt-0.5 font-mono">{server.user}</dd>
                    </div>
                    <div>
                        <dt className="text-muted-foreground text-[11px] font-medium">Status</dt>
                        <dd className="mt-1">
                            <StatusBadge status={server.status} type={server.statusType} />
                        </dd>
                    </div>
                </dl>
            </SettingsSection>

            <SettingsSection
                title="Server settings"
                description="The SSH key and the certificate authority of this server."
            >
                <div className="grid gap-3 sm:grid-cols-2">
                    <Link
                        href={`/server/${server.uuid}/private-key`}
                        className="hover:border-foreground/20 flex items-center gap-3 rounded-xl border p-3 transition-colors"
                    >
                        <span className="bg-muted text-muted-foreground flex size-9 shrink-0 items-center justify-center rounded-lg border">
                            <KeyRound aria-hidden="true" className="size-4" />
                        </span>
                        <span className="min-w-0">
                            <span className="block text-[13px] font-semibold">Private Key</span>
                            <span className="text-muted-foreground block truncate text-[11px]">
                                {server.privateKey || 'No private key selected'}
                            </span>
                        </span>
                    </Link>
                    <Link
                        href={`/server/${server.uuid}/ca-certificate`}
                        className="hover:border-foreground/20 flex items-center gap-3 rounded-xl border p-3 transition-colors"
                    >
                        <span className="bg-muted text-muted-foreground flex size-9 shrink-0 items-center justify-center rounded-lg border">
                            <FileLock2 aria-hidden="true" className="size-4" />
                        </span>
                        <span className="min-w-0">
                            <span className="block text-[13px] font-semibold">CA Certificate</span>
                            <span className="text-muted-foreground block truncate text-[11px]">
                                Sign the database certificates of this server
                            </span>
                        </span>
                    </Link>
                </div>
                <p className="text-muted-foreground mt-4 text-[12px]">
                    Validate the connection to install the prerequisites and Docker, then the server can host
                    resources.{' '}
                    <Link href="/servers" className={buttonVariants({ variant: 'link', size: 'sm' })}>
                        Back to servers
                    </Link>
                </p>
            </SettingsSection>

            <ValidationDialog
                open={open}
                onOpenChange={setOpen}
                validation={validation}
                asking={asking}
                onStart={start}
            />
        </ServerShell>
    );
}
