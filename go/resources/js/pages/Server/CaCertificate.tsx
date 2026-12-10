import { router, useForm } from '@inertiajs/react';
import { Copy, FileLock2 } from 'lucide-react';
import { useEffect, useState } from 'react';
import { toast } from '@ui-sdk/react/toast';

import type { Shell } from '@/components/app-shell/types';
import ServerShell, { SettingsSection, StatusBadge } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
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
    exists: boolean;
    commonName: string;
    validUntil: string;
    status: string;
    statusType: 'success' | 'warning' | 'error';
    content: string;
}

interface CaCertificateProps {
    shell: Shell;
    server: ServerSummary;
    certificate: Certificate;
    canManage: boolean;
    mountPath: string;
}

const textareaClass =
    'border-input dark:bg-input/30 flex min-h-72 w-full rounded-md border bg-transparent px-3 py-2 font-mono text-xs shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]';

export default function ServerCaCertificate({
    shell,
    server,
    certificate,
    canManage,
    mountPath,
}: CaCertificateProps) {
    const [showCertificate, setShowCertificate] = useState(false);
    const [confirmSave, setConfirmSave] = useState(false);
    const [confirmRegenerate, setConfirmRegenerate] = useState(false);
    const [confirmationText, setConfirmationText] = useState('');
    const form = useForm({ certificate: certificate.content });

    useEffect(() => {
        form.setData('certificate', certificate.content);
    }, [certificate.content]);

    const copyMount = async () => {
        try {
            await navigator.clipboard.writeText(mountPath);
            toast.success('Mount copied to clipboard.');
        } catch {
            toast.error('Failed to copy the mount.');
        }
    };

    const save = () => {
        form.post(`/server/${server.uuid}/ca-certificate`, {
            preserveScroll: true,
            onSuccess: () => {
                setConfirmSave(false);
                setConfirmationText('');
            },
        });
    };

    const regenerate = () => {
        router.post(
            `/server/${server.uuid}/ca-certificate/regenerate`,
            {},
            {
                preserveScroll: true,
                onSuccess: () => {
                    setConfirmRegenerate(false);
                    setConfirmationText('');
                    setShowCertificate(true);
                },
            },
        );
    };

    return (
        <ServerShell shell={shell} server={server} active="ca-certificate">
            <SettingsSection
                title="CA certificate"
                description="Manage the certificate authority used to sign database certificates on this server."
                actions={
                    certificate.exists ? (
                        <StatusBadge status={certificate.status} type={certificate.statusType} />
                    ) : null
                }
            >
                <p className="bg-muted/50 text-muted-foreground rounded-lg border px-3 py-2 text-[12px]">
                    Mount the CA certificate into containers that connect to databases over SSL. Re-deploy affected
                    databases and resources after replacing or regenerating it.{' '}
                    <a
                        className="text-foreground font-medium underline underline-offset-4"
                        href="https://coolify.io/docs/databases/ssl"
                        target="_blank"
                        rel="noreferrer"
                    >
                        Read the SSL guide.
                    </a>
                </p>

                <div className="mt-4">
                    <p className="text-muted-foreground mb-1.5 text-[11px] font-medium">Read-only bind mount</p>
                    <div className="flex items-center gap-2 rounded-md border bg-transparent px-3 py-2">
                        <code className="min-w-0 flex-1 truncate font-mono text-[11px]">{mountPath}</code>
                        <Button type="button" variant="outline" size="sm" onClick={() => void copyMount()}>
                            <Copy aria-hidden="true" className="size-3.5" />
                            Copy
                        </Button>
                    </div>
                </div>

                {certificate.exists ? (
                    <p className="text-muted-foreground mt-4 text-[12px]">
                        {certificate.commonName}, valid until{' '}
                        {new Date(certificate.validUntil).toISOString().slice(0, 10)}.
                    </p>
                ) : (
                    <p className="text-muted-foreground mt-4 text-[12px]">
                        This server has no CA certificate yet. Regenerate one before you replace its content.
                    </p>
                )}
            </SettingsSection>

            <SettingsSection
                title="Certificate content"
                description="Review or replace the PEM certificate stored on this server."
                actions={
                    <div className="flex items-center gap-2">
                        <Button type="button" variant="outline" onClick={() => setShowCertificate((shown) => !shown)}>
                            {showCertificate ? 'Hide certificate' : 'Show certificate'}
                        </Button>
                        {canManage ? (
                            <>
                                <Button
                                    type="button"
                                    onClick={() => setConfirmSave(true)}
                                    disabled={!certificate.exists}
                                >
                                    Save certificate
                                </Button>
                                <Button type="button" variant="outline" onClick={() => setConfirmRegenerate(true)}>
                                    Regenerate
                                </Button>
                            </>
                        ) : null}
                    </div>
                }
            >
                {showCertificate ? (
                    <div className="flex flex-col gap-2">
                        <Label htmlFor="certificateContent">PEM certificate</Label>
                        <textarea
                            id="certificateContent"
                            value={form.data.certificate}
                            onChange={(event) => form.setData('certificate', event.target.value)}
                            rows={15}
                            spellCheck={false}
                            placeholder="Paste or edit CA certificate content here..."
                            className={textareaClass}
                        />
                        {form.errors.certificate ? (
                            <p className="text-destructive text-xs">{form.errors.certificate}</p>
                        ) : null}
                    </div>
                ) : (
                    <div className="bg-muted/40 flex min-h-72 flex-col items-center justify-center rounded-lg px-6 text-center ring-1 ring-border">
                        <FileLock2 aria-hidden="true" className="text-muted-foreground/60 size-8" />
                        <p className="mt-3 text-[13px] font-medium">Certificate hidden</p>
                        <p className="text-muted-foreground mt-1 text-[12px]">
                            Show the certificate to review or edit its contents.
                        </p>
                    </div>
                )}
            </SettingsSection>

            <Dialog open={confirmSave} onOpenChange={setConfirmSave}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Confirm changing of CA Certificate?</DialogTitle>
                        <DialogDescription>
                            This overwrites the CA file on the server and regenerates the database certificates it
                            signed. Redeploy affected databases and resources.
                        </DialogDescription>
                    </DialogHeader>
                    <div className="flex flex-col gap-2">
                        <Label htmlFor="ca-save-path">CA Certificate Path</Label>
                        <Input
                            id="ca-save-path"
                            value={confirmationText}
                            onChange={(event) => setConfirmationText(event.target.value)}
                            placeholder="/data/coolify/ssl/coolify-ca.crt"
                        />
                    </div>
                    <DialogFooter>
                        <Button
                            type="button"
                            onClick={save}
                            disabled={form.processing || confirmationText !== '/data/coolify/ssl/coolify-ca.crt'}
                        >
                            Save Certificate
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog open={confirmRegenerate} onOpenChange={setConfirmRegenerate}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Confirm Regenerate Certificate?</DialogTitle>
                        <DialogDescription>
                            This replaces the current CA certificate with a newly generated certificate. Database
                            certificates signed by the old CA are regenerated.
                        </DialogDescription>
                    </DialogHeader>
                    <div className="flex flex-col gap-2">
                        <Label htmlFor="ca-regenerate-path">CA Certificate Path</Label>
                        <Input
                            id="ca-regenerate-path"
                            value={confirmationText}
                            onChange={(event) => setConfirmationText(event.target.value)}
                            placeholder="/data/coolify/ssl/coolify-ca.crt"
                        />
                    </div>
                    <DialogFooter>
                        <Button
                            type="button"
                            onClick={regenerate}
                            disabled={confirmationText !== '/data/coolify/ssl/coolify-ca.crt'}
                        >
                            Regenerate Certificate
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </ServerShell>
    );
}
