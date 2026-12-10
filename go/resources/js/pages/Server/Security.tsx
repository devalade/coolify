import { useForm } from '@inertiajs/react';
import { KeyRound, ShieldCheck, Terminal } from 'lucide-react';
import { useState } from 'react';
import { toast } from '@ui-sdk/react/toast';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U15ServerShell from '@/components/server/U15ServerShell';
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
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

interface HostKey {
    mode: string;
    instanceMode: string;
    fingerprints: string[];
    pending: string[];
    pendingHash: string;
    disabled: boolean;
    source: string;
    trustedAt: string;
}

interface SecurityProps {
    shell: Shell;
    server: ServerSummary;
    hostKey: HostKey;
    terminal: { enabled: boolean };
    canManage: boolean;
}

const sourceLabels: Record<string, string> = {
    tofu: 'Saved on the first connection',
    upgrade: 'Saved on the first connection after the Coolify upgrade',
    transfer: 'Moved with the server transfer',
    manual: 'Saved by a user',
};

function PasswordAction({
    open,
    onOpenChange,
    title,
    description,
    submitLabel,
    action,
    confirmName,
    serverName,
    destructive,
    extra,
}: {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    title: string;
    description: string;
    submitLabel: string;
    action: string;
    confirmName: boolean;
    serverName: string;
    destructive?: boolean;
    extra?: Record<string, unknown>;
}) {
    const form = useForm<{ password: string; confirmation: string }>({ password: '', confirmation: '' });

    const submit = () => {
        form.transform((data) => ({ ...data, ...extra }));
        form.post(action, {
            preserveScroll: true,
            onSuccess: () => {
                form.reset();
                onOpenChange(false);
            },
            onError: (errors) => {
                if (errors.password) {
                    toast.error(errors.password);
                }
            },
        });
    };

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{title}</DialogTitle>
                    <DialogDescription>{description}</DialogDescription>
                </DialogHeader>
                <div className="flex flex-col gap-4">
                    {confirmName ? (
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="confirmation">Type the server name to confirm</Label>
                            <Input
                                id="confirmation"
                                value={form.data.confirmation}
                                onChange={(event) => form.setData('confirmation', event.target.value)}
                                placeholder={serverName}
                                autoComplete="off"
                            />
                        </div>
                    ) : null}
                    <div className="flex flex-col gap-2">
                        <Label htmlFor="password">Your password</Label>
                        <Input
                            id="password"
                            type="password"
                            value={form.data.password}
                            onChange={(event) => form.setData('password', event.target.value)}
                            autoComplete="current-password"
                        />
                    </div>
                </div>
                <DialogFooter>
                    <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                        Cancel
                    </Button>
                    <Button
                        type="button"
                        variant={destructive ? 'destructive' : 'default'}
                        disabled={form.processing || (confirmName && form.data.confirmation !== serverName)}
                        onClick={submit}
                    >
                        {submitLabel}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

export default function ServerSecurity({ shell, server, hostKey, terminal, canManage }: SecurityProps) {
    const [dialog, setDialog] = useState<'trust' | 'reset' | 'toggle' | 'terminal' | null>(null);
    const [mode, setMode] = useState(hostKey.mode);
    const modeForm = useForm({ mode: hostKey.mode });

    const saveMode = (next: string) => {
        setMode(next);
        modeForm.transform(() => ({ mode: next }));
        modeForm.post(`/server/${server.uuid}/security/host-key/mode`, {
            preserveScroll: true,
            onError: (errors) => {
                setMode(hostKey.mode);
                toast.error(errors.mode ?? errors.hostKey ?? 'The mode could not be saved.');
            },
        });
    };

    const badge = () => {
        if (hostKey.pending.length > 0) {
            return <span className="text-[11px] font-medium text-error">Key changed</span>;
        }
        if (mode === 'off') {
            return <span className="text-[11px] font-medium text-warning">Check off</span>;
        }
        if (hostKey.fingerprints.length > 0) {
            return <span className="text-[11px] font-medium text-success">Trusted, {mode} mode</span>;
        }

        return <span className="text-muted-foreground text-[11px] font-medium">No key yet</span>;
    };

    return (
        <U15ServerShell shell={shell} server={server} active="security">
            {hostKey.pending.length > 0 ? (
                <div className="border-error/30 bg-error/5 rounded-xl border px-4 py-3">
                    <p className="text-error text-[13px] font-semibold">The SSH host key of this server changed</p>
                    {hostKey.pending.map((fingerprint) => (
                        <code key={fingerprint} className="mt-1 block font-mono text-[11px] break-all">
                            {fingerprint}
                        </code>
                    ))}
                    <p className="text-muted-foreground mt-2 text-[12px]">
                        {mode === 'enforce'
                            ? 'Coolify does not connect until you trust or reset the key.'
                            : 'Coolify still connects (warn mode).'}{' '}
                        Expected after a reinstall. Otherwise, compare the key on the server before you trust it.
                    </p>
                </div>
            ) : null}

            <SettingsSection
                title="SSH host key"
                description="Coolify trusts the first host key of the server. Later, a different key is reported (warn mode, the default) or refused (enforce mode). The setting below sets enforce mode for this server only."
                actions={
                    canManage ? (
                        <div className="flex flex-wrap items-center gap-2">
                            {hostKey.pending.length > 0 ? (
                                <Button size="sm" onClick={() => setDialog('trust')}>
                                    Trust new key
                                </Button>
                            ) : null}
                            <Button size="sm" variant="outline" onClick={() => setDialog('reset')}>
                                Reset
                            </Button>
                            <Button
                                size="sm"
                                variant={hostKey.disabled ? 'default' : 'destructive'}
                                onClick={() => setDialog('toggle')}
                            >
                                {hostKey.disabled ? 'Enable check' : 'Disable check'}
                            </Button>
                        </div>
                    ) : null
                }
            >
                <div className="flex flex-col gap-4">
                    <div className="flex items-start gap-3">
                        <span className="bg-muted text-muted-foreground flex size-9 shrink-0 items-center justify-center rounded-lg border">
                            <KeyRound aria-hidden="true" className="size-4" />
                        </span>
                        <div className="min-w-0 flex-1">
                            <div className="flex items-center gap-2">{badge()}</div>
                            {hostKey.fingerprints.length > 0 ? (
                                hostKey.fingerprints.map((fingerprint) => (
                                    <code key={fingerprint} className="mt-1 block font-mono text-[11px] break-all">
                                        {fingerprint}
                                    </code>
                                ))
                            ) : (
                                <p className="mt-1 text-[13px] font-medium">No key yet</p>
                            )}
                            <p className="text-muted-foreground mt-1 text-[11px]">
                                {hostKey.fingerprints.length > 0
                                    ? `${sourceLabels[hostKey.source] ?? 'Saved'}${hostKey.trustedAt ? ` · Trusted ${hostKey.trustedAt} UTC` : ''} · `
                                    : 'Saved on the next connection · '}
                                Mode: {mode}
                                {mode === 'enforce' && hostKey.instanceMode !== 'enforce'
                                    ? ' (set for this server)'
                                    : ''}
                            </p>
                        </div>
                    </div>

                    {mode === 'off' ? (
                        <p className="rounded-lg border border-warning/30 bg-warning/5 px-3 py-2 text-[12px]">
                            {hostKey.disabled
                                ? 'Disabled for this server.'
                                : 'Disabled for this instance (SSH_HOST_KEY_CHECKING=off).'}
                        </p>
                    ) : null}

                    {canManage &&
                    hostKey.instanceMode !== 'enforce' &&
                    hostKey.instanceMode !== 'off' &&
                    !hostKey.disabled ? (
                        <div className="flex max-w-sm flex-col gap-2">
                            <Label>When the host key changes</Label>
                            <Select value={mode} onValueChange={(value) => saveMode(String(value))}>
                                <SelectTrigger>
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="warn">Warn and connect</SelectItem>
                                    <SelectItem value="enforce">Refuse to connect (enforce)</SelectItem>
                                </SelectContent>
                            </Select>
                            <p className="text-muted-foreground text-[11px]">
                                Warn: Coolify connects and reports the new key. Enforce: Coolify refuses to connect
                                until you trust or reset the new key, so deployments, backups, and checks on this server
                                stop.
                            </p>
                        </div>
                    ) : null}
                </div>
            </SettingsSection>

            <SettingsSection
                title="Terminal access"
                description="Control dashboard terminal access for this server and its containers."
                actions={
                    canManage ? (
                        <Button
                            size="sm"
                            variant={terminal.enabled ? 'destructive' : 'default'}
                            onClick={() => setDialog('terminal')}
                        >
                            {terminal.enabled ? 'Disable terminal' : 'Enable terminal'}
                        </Button>
                    ) : null
                }
            >
                <div className="flex items-start gap-3">
                    <span className="bg-muted text-muted-foreground flex size-9 shrink-0 items-center justify-center rounded-lg border">
                        <Terminal aria-hidden="true" className="size-4" />
                    </span>
                    <div>
                        <p className="flex items-center gap-2 text-[13px] font-medium">
                            {terminal.enabled ? 'Dashboard terminal is available' : 'Dashboard terminal is blocked'}
                            {terminal.enabled ? (
                                <ShieldCheck aria-hidden="true" className="text-success size-3.5" />
                            ) : null}
                        </p>
                        <p className="text-muted-foreground mt-1 max-w-xl text-[12px] leading-5">
                            This setting applies to every user, including administrators and the team owner. Only
                            administrators and owners can change it.
                        </p>
                    </div>
                </div>
            </SettingsSection>

            <PasswordAction
                open={dialog === 'trust'}
                onOpenChange={(open) => setDialog(open ? 'trust' : null)}
                title="Trust the new host key?"
                description="Coolify trusts the new host key and stops trusting the old key. Only do this after you compared the new key with the key on the server."
                submitLabel="Trust new key"
                action={`/server/${server.uuid}/security/host-key/trust`}
                confirmName
                serverName={server.name}
                extra={{ pendingKeyHash: hostKey.pendingHash }}
            />
            <PasswordAction
                open={dialog === 'reset'}
                onOpenChange={(open) => setDialog(open ? 'reset' : null)}
                title="Reset the host key?"
                description="Coolify removes the trusted key and the new key, and trusts the key that the server sends on the next connection."
                submitLabel="Reset host key"
                action={`/server/${server.uuid}/security/host-key/reset`}
                confirmName
                serverName={server.name}
                destructive
            />
            <PasswordAction
                open={dialog === 'toggle'}
                onOpenChange={(open) => setDialog(open ? 'toggle' : null)}
                title={hostKey.disabled ? 'Enable the host key check?' : 'Disable the host key check?'}
                description={
                    hostKey.disabled
                        ? 'Coolify checks the host key of this server again.'
                        : 'Coolify does not check the host key of this server. Use this only for a server that changes its host key often, for example a load balancer address or a server that you rebuild often.'
                }
                submitLabel={hostKey.disabled ? 'Enable check' : 'Disable check'}
                action={`/server/${server.uuid}/security/host-key/check`}
                confirmName
                serverName={server.name}
                destructive={!hostKey.disabled}
                extra={{ disabled: !hostKey.disabled }}
            />
            <PasswordAction
                open={dialog === 'terminal'}
                onOpenChange={(open) => setDialog(open ? 'terminal' : null)}
                title={terminal.enabled ? 'Disable terminal access?' : 'Enable terminal access?'}
                description={
                    terminal.enabled
                        ? 'Disable terminal access for this server and all of its containers. The change takes effect immediately for every user.'
                        : 'Enable terminal access for this server and all of its containers. The change takes effect immediately for every user.'
                }
                submitLabel={terminal.enabled ? 'Disable terminal' : 'Enable terminal'}
                action={`/server/${server.uuid}/security/terminal`}
                confirmName
                serverName={server.name}
                destructive={terminal.enabled}
            />
        </U15ServerShell>
    );
}
