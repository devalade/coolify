import { router, useForm } from '@inertiajs/react';
import { useState } from 'react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection, StatusBadge } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import ServerShell from '@/components/server/ServerShell';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

interface TunnelToken {
    id: number;
    name: string;
}

interface DNSConflict {
    recordId: string;
    current: string;
    hostname: string;
    tokenId: number;
}

interface CloudflareTunnelProps {
    shell: Shell;
    server: ServerSummary;
    canManage: boolean;
    enabled: boolean;
    functional: boolean;
    tunnelId: string;
    tunnelName: string;
    port: number;
    tokens: TunnelToken[];
    hasCloudflare: boolean;
    ipPrevious: string;
    dnsConflict: DNSConflict | null;
}

export default function ServerCloudflareTunnel({
    shell,
    server,
    canManage,
    enabled,
    functional,
    tunnelId,
    tunnelName,
    port,
    tokens,
    hasCloudflare,
    ipPrevious,
    dnsConflict,
}: CloudflareTunnelProps) {
    const api = useForm({
        cloudflareIntegrationTokenId: tokens[0]?.id ?? 0,
        apiSshDomain: '',
    });
    const automated = useForm({ cloudflare_token: '', ssh_domain: '' });
    const [showExisting, setShowExisting] = useState(false);

    const post = (path: string) =>
        router.post(`/server/${server.uuid}/cloudflare-tunnel/${path}`, {}, { preserveScroll: true });

    return (
        <ServerShell shell={shell} server={server} active="cloudflare-tunnel">
            <SettingsSection
                title="Cloudflare Tunnel"
                description="Proxy SSH traffic through Cloudflare so the server SSH port can remain closed."
                actions={
                    <div className="flex items-center gap-2">
                        {enabled && canManage ? (
                            <Button size="sm" onClick={() => post('update')}>
                                Update Cloudflare Tunnel
                            </Button>
                        ) : null}
                        {enabled ? <StatusBadge status="Enabled" type="success" /> : null}
                    </div>
                }
            >
                {enabled ? (
                    <>
                        {tunnelId ? (
                            <p className="text-muted-foreground mb-3 text-[12px]">
                                Coolify manages this tunnel through the Cloudflare API (tunnel <code>{tunnelName}</code>
                                ).
                            </p>
                        ) : null}
                        <p className="border-warning/30 bg-warning/5 rounded-lg border px-3 py-2 text-[12px]">
                            The server IP must be restored to its direct address after disabling the tunnel.
                        </p>
                        {canManage ? (
                            <div className="mt-4">
                                <Button variant="outline" size="sm" onClick={() => post('toggle')}>
                                    Disable Cloudflare Tunnel
                                </Button>
                                <p className="text-muted-foreground mt-2 text-[11px]">
                                    {ipPrevious
                                        ? 'The server IP address will be restored to its previous value.'
                                        : 'You must manually restore the direct server IP address after disabling the tunnel.'}
                                </p>
                            </div>
                        ) : null}
                    </>
                ) : !functional ? (
                    <div className="flex flex-col gap-3">
                        <p className="border-info/30 bg-info/5 rounded-lg border px-3 py-2 text-[12px]">
                            Automated configuration requires a validated server, a Cloudflare token, and an SSH domain.
                            You can also mark a manual configuration as complete.
                        </p>
                        {canManage ? (
                            <div>
                                <Button variant="outline" size="sm" onClick={() => post('manual')}>
                                    I configured the tunnel manually
                                </Button>
                            </div>
                        ) : null}
                    </div>
                ) : !canManage ? (
                    <p className="border-error/30 bg-error/5 rounded-lg border px-3 py-2 text-[12px]">
                        You do not have permission to configure Cloudflare Tunnel for this server.
                    </p>
                ) : (
                    <>
                        {tokens.length === 0 ? (
                            <div className="border-info/30 bg-info/5 rounded-lg border px-3 py-2 text-[12px]">
                                <p>
                                    {hasCloudflare
                                        ? 'Enable the Cloudflare Tunnel capability on a Cloudflare token'
                                        : 'Add a Cloudflare token with the DNS and Cloudflare Tunnel capabilities'}{' '}
                                    in{' '}
                                    <a className="underline" href="/security/integration-tokens">
                                        Integration tokens
                                    </a>
                                    . The token needs Account - Cloudflare Tunnel - Edit, Zone - DNS - Edit, and Zone -
                                    Zone - Read.
                                </p>
                            </div>
                        ) : (
                            <form
                                className="flex flex-col gap-4"
                                onSubmit={(event) => {
                                    event.preventDefault();
                                    api.post(`/server/${server.uuid}/cloudflare-tunnel/api`, { preserveScroll: true });
                                }}
                            >
                                <div className="grid gap-4 lg:grid-cols-2">
                                    <div className="flex flex-col gap-2">
                                        <Label>Cloudflare token</Label>
                                        <Select
                                            value={String(api.data.cloudflareIntegrationTokenId)}
                                            onValueChange={(value) =>
                                                api.setData('cloudflareIntegrationTokenId', Number(value))
                                            }
                                        >
                                            <SelectTrigger>
                                                <SelectValue placeholder="Select a token" />
                                            </SelectTrigger>
                                            <SelectContent>
                                                {tokens.map((token) => (
                                                    <SelectItem key={token.id} value={String(token.id)}>
                                                        {token.name}
                                                    </SelectItem>
                                                ))}
                                            </SelectContent>
                                        </Select>
                                        {api.errors.cloudflareIntegrationTokenId ? (
                                            <p className="text-error text-[11px]">
                                                {api.errors.cloudflareIntegrationTokenId}
                                            </p>
                                        ) : null}
                                    </div>
                                    <div className="flex flex-col gap-2">
                                        <Label htmlFor="apiSshDomain">SSH hostname</Label>
                                        <Input
                                            id="apiSshDomain"
                                            value={api.data.apiSshDomain}
                                            placeholder="ssh.example.com"
                                            onChange={(event) => api.setData('apiSshDomain', event.target.value)}
                                        />
                                        {api.errors.apiSshDomain ? (
                                            <p className="text-error text-[11px]">{api.errors.apiSshDomain}</p>
                                        ) : null}
                                        <p className="text-muted-foreground text-[11px]">
                                            A hostname in a zone of the selected token. Cloudflare routes it to SSH port{' '}
                                            {port} of this server.
                                        </p>
                                    </div>
                                </div>
                                <div className="flex justify-end">
                                    <Button type="submit" disabled={api.processing}>
                                        Set up tunnel
                                    </Button>
                                </div>
                            </form>
                        )}

                        {dnsConflict ? (
                            <div className="border-warning/30 bg-warning/5 mt-4 rounded-lg border px-3 py-2 text-[12px]">
                                <p className="font-medium">A DNS record already exists</p>
                                <p className="text-muted-foreground mt-1">
                                    {dnsConflict.hostname} already points to {dnsConflict.current}. Replace it with the
                                    tunnel record to continue.
                                </p>
                                <div className="mt-3">
                                    <Button
                                        size="sm"
                                        onClick={() =>
                                            router.post(
                                                `/server/${server.uuid}/cloudflare-tunnel/replace-dns`,
                                                {
                                                    tokenId: dnsConflict.tokenId,
                                                    hostname: dnsConflict.hostname,
                                                    recordId: dnsConflict.recordId,
                                                    current: dnsConflict.current,
                                                },
                                                { preserveScroll: true },
                                            )
                                        }
                                    >
                                        Replace DNS record
                                    </Button>
                                </div>
                            </div>
                        ) : null}

                        <div className="mt-4 border-t pt-4">
                            <button
                                type="button"
                                className="text-[12px] font-medium"
                                onClick={() => setShowExisting((value) => !value)}
                            >
                                {showExisting ? '−' : '+'} Use an existing tunnel with its tunnel token
                            </button>
                            {showExisting ? (
                                <form
                                    className="mt-4 flex flex-col gap-4"
                                    onSubmit={(event) => {
                                        event.preventDefault();
                                        automated.post(`/server/${server.uuid}/cloudflare-tunnel/automated`, {
                                            preserveScroll: true,
                                        });
                                    }}
                                >
                                    <p className="text-muted-foreground text-[11px]">
                                        For a tunnel you created in the Cloudflare dashboard. Coolify does not need a
                                        Cloudflare API token for this.
                                    </p>
                                    <div className="grid gap-4 lg:grid-cols-2">
                                        <div className="flex flex-col gap-2">
                                            <Label htmlFor="cloudflare_token">Tunnel token</Label>
                                            <Input
                                                id="cloudflare_token"
                                                type="password"
                                                value={automated.data.cloudflare_token}
                                                onChange={(event) =>
                                                    automated.setData('cloudflare_token', event.target.value)
                                                }
                                            />
                                            {automated.errors.cloudflare_token ? (
                                                <p className="text-error text-[11px]">
                                                    {automated.errors.cloudflare_token}
                                                </p>
                                            ) : null}
                                        </div>
                                        <div className="flex flex-col gap-2">
                                            <Label htmlFor="ssh_domain">SSH domain</Label>
                                            <Input
                                                id="ssh_domain"
                                                value={automated.data.ssh_domain}
                                                onChange={(event) =>
                                                    automated.setData('ssh_domain', event.target.value)
                                                }
                                            />
                                            {automated.errors.ssh_domain ? (
                                                <p className="text-error text-[11px]">{automated.errors.ssh_domain}</p>
                                            ) : null}
                                        </div>
                                    </div>
                                    <div className="flex justify-end">
                                        <Button type="submit" disabled={automated.processing}>
                                            Configure tunnel
                                        </Button>
                                    </div>
                                </form>
                            ) : null}
                        </div>

                        <div className="mt-4">
                            <Button variant="ghost" size="sm" onClick={() => post('manual')}>
                                I configured the tunnel manually
                            </Button>
                        </div>
                    </>
                )}
            </SettingsSection>
        </ServerShell>
    );
}
