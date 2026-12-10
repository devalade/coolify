import { router } from '@inertiajs/react';
import { RefreshCw, Trash2 } from 'lucide-react';
import { useEffect, useState } from 'react';
import { toast } from '@ui-sdk/react/toast';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection, StatusBadge } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U14ServerShell from '@/components/server/U14ServerShell';
import { Button } from '@/components/ui/button';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

interface Certificate {
    id: string;
    resolver: string;
    main_domain: string;
    sans: string[];
    store: string | null;
    expires_at: string | null;
    in_use: boolean | null;
}

interface Backup {
    name: string;
    created_at: string;
    size: number;
}

interface CertificatesProps {
    shell: Shell;
    server: ServerSummary;
    canManage: boolean;
    isFunctional: boolean;
    isTraefik: boolean;
    pendingRestart: boolean;
}

export default function ServerProxyCertificates({
    shell,
    server,
    canManage,
    isFunctional,
    isTraefik,
    pendingRestart,
}: CertificatesProps) {
    const [certificates, setCertificates] = useState<Certificate[]>([]);
    const [backups, setBackups] = useState<Backup[]>([]);
    const [loading, setLoading] = useState(false);
    const [loaded, setLoaded] = useState(false);
    const [error, setError] = useState('');
    const [deleteTarget, setDeleteTarget] = useState<Certificate | null>(null);
    const [confirmation, setConfirmation] = useState('');
    const [restoreTarget, setRestoreTarget] = useState<Backup | null>(null);
    const [restartAfterRestore, setRestartAfterRestore] = useState(true);
    const [backupToDelete, setBackupToDelete] = useState<Backup | null>(null);

    const load = () => {
        if (!isFunctional || !isTraefik) {
            setLoaded(true);

            return;
        }
        setLoading(true);
        setError('');
        void fetch(`/server/${server.uuid}/proxy/certificates/data`, { headers: { Accept: 'application/json' } })
            .then(async (response) => {
                const body = (await response.json()) as {
                    certificates?: Certificate[];
                    backups?: Backup[];
                    error?: string;
                    message?: string;
                };
                if (!response.ok) {
                    throw new Error(body.message ?? 'The certificates could not be loaded.');
                }
                setCertificates(body.certificates ?? []);
                setBackups(body.backups ?? []);
                setError(body.error ?? '');
            })
            .catch((reason: unknown) => {
                setError(reason instanceof Error ? reason.message : 'The certificates could not be loaded.');
            })
            .finally(() => {
                setLoading(false);
                setLoaded(true);
            });
    };

    useEffect(load, [server.uuid, isFunctional, isTraefik]);

    const post = (url: string, data: Record<string, string>, onDone?: () => void) => {
        router.post(`/server/${server.uuid}${url}`, data, {
            preserveScroll: true,
            onSuccess: () => {
                onDone?.();
                load();
            },
            onError: () => toast.error('The action could not be completed.'),
        });
    };

    const unused = certificates.filter((certificate) => certificate.in_use === false);

    return (
        <U14ServerShell shell={shell} server={server} active="proxy" activeSub="certificates">
            <SettingsSection
                title="TLS certificates"
                description="Review certificates stored in Traefik's acme.json file."
                actions={
                    <div className="flex flex-wrap items-center gap-2">
                        {pendingRestart ? <StatusBadge status="Restart required" type="warning" /> : null}
                        {unused.length > 0 && canManage ? (
                            <Button
                                type="button"
                                variant="outline"
                                size="sm"
                                onClick={() => post('/proxy/certificates/delete-unused', {})}
                            >
                                Delete unused ({unused.length})
                            </Button>
                        ) : null}
                        <Button type="button" variant="outline" size="sm" onClick={load} disabled={loading}>
                            <RefreshCw aria-hidden="true" className="size-3.5" />
                            Refresh
                        </Button>
                    </div>
                }
            >
                {!isFunctional ? (
                    <EmptyState
                        title="Server validation required"
                        description="Validate this server before viewing its TLS certificates."
                    />
                ) : !isTraefik ? (
                    <EmptyState
                        title="Traefik required"
                        description="TLS certificate management is available for the Traefik proxy."
                    />
                ) : loading && !loaded ? (
                    <p className="text-muted-foreground text-[12px]">Loading TLS certificates…</p>
                ) : error ? (
                    <p className="text-destructive text-[12px]">{error}</p>
                ) : certificates.length === 0 ? (
                    <EmptyState
                        title="No TLS certificates found"
                        description="Traefik's ACME storage does not contain certificate entries."
                    />
                ) : (
                    <div className="overflow-x-auto rounded-lg border">
                        <table className="w-full min-w-3xl text-[12px]">
                            <thead className="bg-muted/50 text-muted-foreground text-[11px]">
                                <tr>
                                    <th className="px-3 py-2 text-left font-medium">Domain</th>
                                    <th className="px-3 py-2 text-left font-medium">Resolver</th>
                                    <th className="px-3 py-2 text-left font-medium">Alternative names</th>
                                    <th className="px-3 py-2 text-left font-medium">Expires</th>
                                    <th className="px-3 py-2 text-right font-medium">Actions</th>
                                </tr>
                            </thead>
                            <tbody>
                                {certificates.map((certificate) => (
                                    <tr key={certificate.id} className="border-t">
                                        <td className="px-3 py-2">
                                            <div className="flex flex-col items-start gap-1">
                                                <span className="font-medium">{certificate.main_domain}</span>
                                                {certificate.in_use === false ? (
                                                    <StatusBadge status="Not used" type="warning" />
                                                ) : null}
                                            </div>
                                        </td>
                                        <td className="px-3 py-2 font-mono text-[11px]">
                                            {certificate.resolver}
                                            {certificate.store ? (
                                                <span className="text-muted-foreground"> ({certificate.store})</span>
                                            ) : null}
                                        </td>
                                        <td className="px-3 py-2">
                                            {certificate.sans.length === 0 ? (
                                                <span className="text-muted-foreground">None</span>
                                            ) : (
                                                <div className="flex max-w-md flex-wrap gap-1">
                                                    {certificate.sans.map((domain) => (
                                                        <span
                                                            key={domain}
                                                            className="bg-muted rounded px-1.5 py-0.5 font-mono text-[10px]"
                                                        >
                                                            {domain}
                                                        </span>
                                                    ))}
                                                </div>
                                            )}
                                        </td>
                                        <td className="px-3 py-2">{certificate.expires_at ?? 'Unknown'}</td>
                                        <td className="px-3 py-2 text-right">
                                            {canManage ? (
                                                <Button
                                                    type="button"
                                                    variant="ghost"
                                                    size="sm"
                                                    aria-label={`Delete certificate for ${certificate.main_domain}`}
                                                    onClick={() => {
                                                        setDeleteTarget(certificate);
                                                        setConfirmation('');
                                                    }}
                                                >
                                                    <Trash2 aria-hidden="true" className="text-destructive size-3.5" />
                                                </Button>
                                            ) : null}
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </SettingsSection>

            {canManage && backups.length > 0 ? (
                <SettingsSection
                    title="acme.json backups"
                    description="Coolify saves a copy of acme.json before it changes the file and keeps the last 10 copies."
                >
                    <div className="overflow-x-auto rounded-lg border">
                        <table className="w-full min-w-2xl text-[12px]">
                            <thead className="bg-muted/50 text-muted-foreground text-[11px]">
                                <tr>
                                    <th className="px-3 py-2 text-left font-medium">Backup</th>
                                    <th className="px-3 py-2 text-left font-medium">Created</th>
                                    <th className="px-3 py-2 text-left font-medium">Size</th>
                                    <th className="px-3 py-2 text-right font-medium">Actions</th>
                                </tr>
                            </thead>
                            <tbody>
                                {backups.map((backup) => (
                                    <tr key={backup.name} className="border-t">
                                        <td className="px-3 py-2 font-mono text-[11px]">{backup.name}</td>
                                        <td className="px-3 py-2">{backup.created_at}</td>
                                        <td className="px-3 py-2">{formatBytes(backup.size)}</td>
                                        <td className="px-3 py-2">
                                            <div className="flex justify-end gap-2">
                                                <Button
                                                    type="button"
                                                    variant="outline"
                                                    size="sm"
                                                    onClick={() => {
                                                        setRestoreTarget(backup);
                                                        setRestartAfterRestore(true);
                                                    }}
                                                >
                                                    Restore
                                                </Button>
                                                <Button
                                                    type="button"
                                                    variant="ghost"
                                                    size="sm"
                                                    onClick={() => setBackupToDelete(backup)}
                                                >
                                                    Delete
                                                </Button>
                                            </div>
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                </SettingsSection>
            ) : null}

            <Dialog open={deleteTarget !== null} onOpenChange={(open) => (open ? undefined : setDeleteTarget(null))}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Delete TLS certificate?</DialogTitle>
                        <DialogDescription>
                            The certificate for {deleteTarget?.main_domain} is removed from acme.json. The proxy keeps
                            using it until you restart it.
                        </DialogDescription>
                    </DialogHeader>
                    <div className="flex flex-col gap-2">
                        <Label htmlFor="certificate-confirmation">Confirm by entering the domain</Label>
                        <Input
                            id="certificate-confirmation"
                            value={confirmation}
                            onChange={(event) => setConfirmation(event.target.value)}
                            placeholder={deleteTarget?.main_domain}
                        />
                    </div>
                    <DialogFooter>
                        <Button
                            type="button"
                            variant="destructive"
                            disabled={confirmation !== deleteTarget?.main_domain}
                            onClick={() => {
                                if (!deleteTarget) {
                                    return;
                                }
                                post('/proxy/certificates/delete', { id: deleteTarget.id }, () =>
                                    setDeleteTarget(null),
                                );
                            }}
                        >
                            Delete certificate
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog open={restoreTarget !== null} onOpenChange={(open) => (open ? undefined : setRestoreTarget(null))}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Restore acme.json backup?</DialogTitle>
                        <DialogDescription>
                            The current acme.json is saved as a new backup, then replaced with the backup from{' '}
                            {restoreTarget?.created_at}.
                        </DialogDescription>
                    </DialogHeader>
                    <label className="flex items-start gap-2 text-[12px]">
                        <input
                            type="checkbox"
                            checked={restartAfterRestore}
                            onChange={(event) => setRestartAfterRestore(event.target.checked)}
                            className="mt-0.5"
                        />
                        Restart the proxy now. Sites on this server are unavailable for a few seconds.
                    </label>
                    <DialogFooter>
                        <Button
                            type="button"
                            onClick={() => {
                                if (!restoreTarget) {
                                    return;
                                }
                                post(
                                    '/proxy/certificates/backups/restore',
                                    { name: restoreTarget.name, restart: restartAfterRestore ? '1' : '0' },
                                    () => setRestoreTarget(null),
                                );
                            }}
                        >
                            Restore backup
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog
                open={backupToDelete !== null}
                onOpenChange={(open) => (open ? undefined : setBackupToDelete(null))}
            >
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Delete acme.json backup?</DialogTitle>
                        <DialogDescription>Delete the backup {backupToDelete?.name}.</DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button
                            type="button"
                            variant="destructive"
                            onClick={() => {
                                if (!backupToDelete) {
                                    return;
                                }
                                post('/proxy/certificates/backups/delete', { name: backupToDelete.name }, () =>
                                    setBackupToDelete(null),
                                );
                            }}
                        >
                            Delete backup
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </U14ServerShell>
    );
}

function EmptyState({ title, description }: { title: string; description: string }) {
    return (
        <div className="flex min-h-28 flex-col items-center justify-center gap-1 rounded-lg border border-dashed px-6 text-center">
            <p className="text-[13px] font-medium">{title}</p>
            <p className="text-muted-foreground max-w-md text-[12px]">{description}</p>
        </div>
    );
}

function formatBytes(value: number): string {
    if (!value) {
        return '0 B';
    }
    const units = ['B', 'KB', 'MB', 'GB'];
    const exponent = Math.min(Math.floor(Math.log(value) / Math.log(1024)), units.length - 1);

    return `${(value / 1024 ** exponent).toFixed(2)} ${units[exponent]}`;
}
