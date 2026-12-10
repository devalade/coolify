import { router, useForm } from '@inertiajs/react';
import { Plus, RefreshCw, Settings, Trash2 } from 'lucide-react';
import { useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import SecurityTabs from '@/components/security/SecurityTabs';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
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

interface Zone {
    id: number;
    name: string;
    accountName: string | null;
    managedRecordsCount: number;
}

interface Token {
    uuid: string;
    name: string;
    provider: string;
    providerName: string;
    capabilities: string[];
    automaticDns: boolean;
    proxiedDns: boolean;
    zoneCount: number;
    zonesSyncedAt: string | null;
    zones: Zone[];
    canUpdate: boolean;
    canDelete: boolean;
}

interface Props {
    shell: Shell;
    tokens: Token[];
    providers: { value: string; label: string }[];
    canCreate: boolean;
}

interface IntegrationForm {
    provider: string;
    name: string;
    token: string;
    capabilities: string[];
    metadata: Record<string, string>;
    automaticDns: boolean;
    proxiedDns: boolean;
}

const emptyForm = (): IntegrationForm => ({
    provider: 'cloudflare',
    name: '',
    token: '',
    capabilities: ['dns'],
    metadata: {},
    automaticDns: true,
    proxiedDns: false,
});

export default function IntegrationTokens({ shell, tokens, providers }: Props) {
    const [creating, setCreating] = useState(false);
    const [editing, setEditing] = useState<Token | null>(null);
    const [deleting, setDeleting] = useState<Token | null>(null);

    const form = useForm<IntegrationForm>(emptyForm());

    const openCreate = () => {
        form.reset();
        form.setData(emptyForm());
        form.clearErrors();
        setCreating(true);
    };

    const openEdit = (token: Token) => {
        form.setData({
            provider: token.provider,
            name: token.name,
            token: '',
            capabilities: [...token.capabilities],
            metadata: {},
            automaticDns: token.automaticDns,
            proxiedDns: token.proxiedDns,
        });
        form.clearErrors();
        setEditing(token);
    };

    const changeProvider = (provider: string) => {
        form.setData({
            ...form.data,
            provider,
            capabilities: provider === 'cloudflare' ? ['dns'] : ['secrets'],
            metadata:
                provider === 'infisical'
                    ? { base_url: 'https://app.infisical.com' }
                    : provider === 'vault'
                      ? { base_url: '' }
                      : {},
        });
    };

    const toggleCapability = (capability: string) => {
        let capabilities = [...form.data.capabilities];
        if (capabilities.includes(capability)) {
            capabilities = capabilities.filter((value) => value !== capability);
        } else {
            capabilities.push(capability);
        }
        if (capabilities.includes('tunnel') && !capabilities.includes('dns')) {
            capabilities.push('dns');
        }
        form.setData('capabilities', capabilities);
    };

    const submitCreate = (event: FormEvent) => {
        event.preventDefault();
        form.post('/security/integration-tokens', {
            preserveScroll: true,
            onSuccess: () => setCreating(false),
        });
    };

    const submitEdit = (event: FormEvent) => {
        event.preventDefault();
        if (!editing) {
            return;
        }
        form.patch(`/security/integration-tokens/${editing.uuid}`, {
            preserveScroll: true,
            onSuccess: () => setEditing(null),
        });
    };

    const deleteToken = () => {
        if (!deleting) {
            return;
        }
        router.delete(`/security/integration-tokens/${deleting.uuid}`, {
            preserveScroll: true,
            onSuccess: () => setDeleting(null),
        });
    };

    return (
        <AppShell shell={shell} title="Integration Tokens">
            <div className="flex flex-col gap-5">
                <SecurityTabs active="integration-tokens" />

                <section className="bg-card rounded-xl border">
                    <header className="flex items-center justify-between gap-3 border-b px-4 py-3">
                        <div>
                            <h2 className="text-[13px] font-semibold">Integration tokens</h2>
                            <p className="text-muted-foreground text-[11px]">
                                Credentials used by third-party integrations such as DNS providers and secret managers.
                            </p>
                        </div>
                        <Button size="sm" onClick={openCreate}>
                            <Plus aria-hidden="true" className="size-3.5" />
                            New token
                        </Button>
                    </header>

                    {tokens.length === 0 ? (
                        <p className="text-muted-foreground p-6 text-center text-[13px]">
                            No integration tokens. Add a provider token to connect a third-party integration.
                        </p>
                    ) : (
                        <ul className="divide-y">
                            {tokens.map((token) => (
                                <li
                                    key={token.uuid}
                                    className="grid min-h-14 grid-cols-[minmax(0,1fr)_8rem_minmax(0,1fr)_2rem] items-center gap-3 px-4 py-2.5"
                                >
                                    <h3 className="truncate text-[13px] font-semibold">{token.name}</h3>
                                    <p className="text-muted-foreground text-center text-[12px]">{token.providerName}</p>
                                    <div className="flex flex-wrap items-center gap-1">
                                        {token.capabilities.map((capability) => (
                                            <Badge key={capability} variant="outline" className="text-[10px] uppercase">
                                                {capability}
                                            </Badge>
                                        ))}
                                        {token.provider === 'cloudflare' && token.automaticDns ? (
                                            <Badge className="bg-green-600 text-[10px] uppercase">Auto DNS</Badge>
                                        ) : null}
                                        {token.provider === 'cloudflare' ? (
                                            <span className="text-muted-foreground text-[11px]">
                                                {token.zoneCount} {token.zoneCount === 1 ? 'zone' : 'zones'}
                                            </span>
                                        ) : null}
                                    </div>
                                    <div className="flex justify-end">
                                        <button
                                            type="button"
                                            aria-label={`Edit ${token.name}`}
                                            className="hover:bg-accent inline-flex size-7 items-center justify-center rounded-md"
                                            onClick={() => openEdit(token)}
                                        >
                                            <Settings aria-hidden="true" className="size-3.5" />
                                        </button>
                                    </div>
                                </li>
                            ))}
                        </ul>
                    )}
                </section>
            </div>

            <Dialog open={creating} onOpenChange={setCreating}>
                <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
                    <DialogHeader>
                        <DialogTitle>New Integration Token</DialogTitle>
                        <DialogDescription>
                            Validate a provider token and add it to this team.
                        </DialogDescription>
                    </DialogHeader>
                    <form onSubmit={submitCreate} className="flex flex-col gap-4">
                        <IntegrationFields
                            form={form}
                            providers={providers}
                            creating
                            onProviderChange={changeProvider}
                            onToggleCapability={toggleCapability}
                        />
                        <DialogFooter>
                            <Button type="button" variant="outline" onClick={() => setCreating(false)}>
                                Cancel
                            </Button>
                            <Button type="submit" disabled={form.processing}>
                                Validate and add
                            </Button>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>

            <Dialog open={editing !== null} onOpenChange={(open) => !open && setEditing(null)}>
                <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
                    <DialogHeader>
                        <DialogTitle>Edit Integration Token</DialogTitle>
                        <DialogDescription>
                            Rotate the secret or change the capabilities of {editing?.name}.
                        </DialogDescription>
                    </DialogHeader>
                    <form onSubmit={submitEdit} className="flex flex-col gap-4">
                        <IntegrationFields
                            form={form}
                            providers={providers}
                            creating={false}
                            providerName={editing?.providerName}
                            onProviderChange={changeProvider}
                            onToggleCapability={toggleCapability}
                        />

                        {editing?.provider === 'cloudflare' ? (
                            <div className="rounded-lg border">
                                <div className="flex items-center justify-between gap-3 p-3">
                                    <div className="text-[12px]">
                                        <p className="font-medium">Domains this token can manage</p>
                                        <p className="text-muted-foreground">
                                            {editing.zoneCount} accessible {editing.zoneCount === 1 ? 'zone' : 'zones'}
                                        </p>
                                        {editing.zonesSyncedAt ? (
                                            <p className="text-muted-foreground">
                                                Last refreshed {new Date(editing.zonesSyncedAt).toLocaleString()}
                                            </p>
                                        ) : null}
                                    </div>
                                    <Button
                                        type="button"
                                        variant="outline"
                                        size="sm"
                                        onClick={() =>
                                            router.post(`/security/integration-tokens/${editing.uuid}/sync-zones`, {}, { preserveScroll: true })
                                        }
                                    >
                                        <RefreshCw aria-hidden="true" className="size-3.5" />
                                        Refresh zones
                                    </Button>
                                </div>
                                {editing.zones.length > 0 ? (
                                    <ul className="max-h-48 divide-y overflow-y-auto border-t">
                                        {editing.zones.map((zone) => (
                                            <li key={zone.id} className="flex items-center justify-between gap-3 px-3 py-2">
                                                <div className="min-w-0">
                                                    <p className="truncate text-[13px] font-medium">{zone.name}</p>
                                                    {zone.accountName ? (
                                                        <p className="text-muted-foreground truncate text-[11px]">
                                                            {zone.accountName}
                                                        </p>
                                                    ) : null}
                                                </div>
                                                {zone.managedRecordsCount > 0 ? (
                                                    <span className="text-muted-foreground shrink-0 text-[11px]">
                                                        {zone.managedRecordsCount} managed{' '}
                                                        {zone.managedRecordsCount === 1 ? 'record' : 'records'}
                                                    </span>
                                                ) : null}
                                            </li>
                                        ))}
                                    </ul>
                                ) : null}
                            </div>
                        ) : null}

                        <DialogFooter className="items-center justify-between">
                            <div>
                                {editing?.canDelete ? (
                                    <Button
                                        type="button"
                                        variant="destructive"
                                        onClick={() => {
                                            setEditing(null);
                                            setDeleting(editing);
                                        }}
                                    >
                                        <Trash2 aria-hidden="true" className="size-3.5" />
                                        Delete
                                    </Button>
                                ) : null}
                            </div>
                            <div className="flex gap-2">
                                <Button type="button" variant="outline" onClick={() => setEditing(null)}>
                                    Cancel
                                </Button>
                                <Button type="submit" disabled={form.processing}>
                                    Validate and save
                                </Button>
                            </div>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>

            <Dialog open={deleting !== null} onOpenChange={(open) => !open && setDeleting(null)}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Delete integration token?</DialogTitle>
                        <DialogDescription>This integration token will be permanently deleted.</DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setDeleting(null)}>
                            Cancel
                        </Button>
                        <Button variant="destructive" onClick={deleteToken}>
                            Delete token
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </AppShell>
    );
}

function IntegrationFields({
    form,
    providers,
    creating,
    providerName,
    onProviderChange,
    onToggleCapability,
}: {
    form: ReturnType<typeof useForm<IntegrationForm>>;
    providers: { value: string; label: string }[];
    creating: boolean;
    providerName?: string;
    onProviderChange: (provider: string) => void;
    onToggleCapability: (capability: string) => void;
}) {
    const provider = form.data.provider;

    return (
        <>
            <div className="grid gap-4 sm:grid-cols-2">
                {creating ? (
                    <div className="grid gap-1.5">
                        <Label htmlFor="u17-integration-provider">Provider</Label>
                        <select
                            id="u17-integration-provider"
                            value={provider}
                            onChange={(event) => onProviderChange(event.target.value)}
                            className="border-input h-9 rounded-md border bg-transparent px-3 text-sm"
                        >
                            {providers.map((option) => (
                                <option key={option.value} value={option.value}>
                                    {option.label}
                                </option>
                            ))}
                        </select>
                    </div>
                ) : (
                    <div className="grid gap-1.5">
                        <Label>Provider</Label>
                        <Input readOnly value={providerName ?? provider} />
                    </div>
                )}
                <div className="grid gap-1.5">
                    <Label htmlFor="u17-integration-name">Token name</Label>
                    <Input
                        id="u17-integration-name"
                        value={form.data.name}
                        placeholder={provider === 'cloudflare' ? 'Production DNS' : 'Production secrets'}
                        onChange={(event) => form.setData('name', event.target.value)}
                    />
                    {form.errors.name ? (
                        <p className="text-destructive-foreground text-[11px]">{form.errors.name}</p>
                    ) : null}
                </div>
            </div>

            {provider === 'infisical' ? (
                <div className="grid gap-4 sm:grid-cols-2">
                    <div className="grid gap-1.5">
                        <Label htmlFor="u17-integration-client-id">Client ID</Label>
                        <Input
                            id="u17-integration-client-id"
                            value={form.data.metadata.client_id ?? ''}
                            placeholder="Machine identity client ID"
                            onChange={(event) =>
                                form.setData('metadata', { ...form.data.metadata, client_id: event.target.value })
                            }
                        />
                    </div>
                    <div className="grid gap-1.5">
                        <Label htmlFor="u17-integration-token">Client secret</Label>
                        <Input
                            id="u17-integration-token"
                            type="password"
                            value={form.data.token}
                            placeholder={creating ? 'Paste the machine identity client secret' : 'Leave blank to keep the current secret'}
                            onChange={(event) => form.setData('token', event.target.value)}
                        />
                    </div>
                    <div className="grid gap-1.5">
                        <Label htmlFor="u17-integration-base-url">Base URL</Label>
                        <Input
                            id="u17-integration-base-url"
                            value={form.data.metadata.base_url ?? ''}
                            placeholder="https://app.infisical.com"
                            onChange={(event) =>
                                form.setData('metadata', { ...form.data.metadata, base_url: event.target.value })
                            }
                        />
                    </div>
                    <div className="grid gap-1.5">
                        <Label htmlFor="u17-integration-timeout">Request timeout (optional)</Label>
                        <Input
                            id="u17-integration-timeout"
                            type="number"
                            min={1}
                            max={300}
                            value={form.data.metadata.timeout ?? ''}
                            placeholder="10"
                            onChange={(event) =>
                                form.setData('metadata', { ...form.data.metadata, timeout: event.target.value })
                            }
                        />
                    </div>
                </div>
            ) : (
                <div className="grid gap-4 sm:grid-cols-2">
                    <div className="grid gap-1.5">
                        <Label htmlFor="u17-integration-token">
                            {provider === 'vault' ? 'Vault token' : 'API token'}
                        </Label>
                        <Input
                            id="u17-integration-token"
                            type="password"
                            value={form.data.token}
                            placeholder={creating ? 'Paste the provider token' : 'Leave blank to keep the current token'}
                            onChange={(event) => form.setData('token', event.target.value)}
                        />
                        {form.errors.token ? (
                            <p className="text-destructive-foreground text-[11px]">{form.errors.token}</p>
                        ) : null}
                        {form.errors.newToken ? (
                            <p className="text-destructive-foreground text-[11px]">{form.errors.newToken}</p>
                        ) : null}
                    </div>
                </div>
            )}

            {provider === 'vault' ? (
                <div className="grid gap-4 sm:grid-cols-2">
                    <div className="grid gap-1.5">
                        <Label htmlFor="u17-vault-base-url">Base URL</Label>
                        <Input
                            id="u17-vault-base-url"
                            value={form.data.metadata.base_url ?? ''}
                            placeholder="https://vault.example.com:8200"
                            onChange={(event) =>
                                form.setData('metadata', { ...form.data.metadata, base_url: event.target.value })
                            }
                        />
                    </div>
                    <div className="grid gap-1.5">
                        <Label htmlFor="u17-vault-namespace">Namespace (optional)</Label>
                        <Input
                            id="u17-vault-namespace"
                            value={form.data.metadata.namespace ?? ''}
                            placeholder="admin/team-a"
                            onChange={(event) =>
                                form.setData('metadata', { ...form.data.metadata, namespace: event.target.value })
                            }
                        />
                    </div>
                </div>
            ) : null}

            {form.errors.metadata ? (
                <p className="text-destructive-foreground text-[11px]">{form.errors.metadata}</p>
            ) : null}
            {form.errors['metadata.base_url'] ? (
                <p className="text-destructive-foreground text-[11px]">{form.errors['metadata.base_url']}</p>
            ) : null}
            {form.errors['metadata.client_id'] ? (
                <p className="text-destructive-foreground text-[11px]">{form.errors['metadata.client_id']}</p>
            ) : null}

            {provider === 'cloudflare' ? (
                <>
                    <fieldset className="rounded-lg border p-2">
                        <legend className="px-1 text-sm font-medium">Capabilities</legend>
                        <div className="flex items-center gap-2 px-1 py-1">
                            <Checkbox
                                id="u17-capability-dns"
                                checked={form.data.capabilities.includes('dns')}
                                disabled={form.data.capabilities.includes('tunnel')}
                                onCheckedChange={() => onToggleCapability('dns')}
                            />
                            <Label htmlFor="u17-capability-dns">DNS</Label>
                        </div>
                        <p className="text-muted-foreground px-7 pb-1 text-[11px]">Manage Cloudflare DNS records.</p>
                        <div className="flex items-center gap-2 px-1 py-1">
                            <Checkbox
                                id="u17-capability-tunnel"
                                checked={form.data.capabilities.includes('tunnel')}
                                onCheckedChange={() => onToggleCapability('tunnel')}
                            />
                            <Label htmlFor="u17-capability-tunnel">Cloudflare Tunnel</Label>
                        </div>
                        <p className="text-muted-foreground px-7 pb-1 text-[11px]">
                            Create and manage tunnels for server SSH. Needs DNS.
                        </p>
                        {form.errors.capabilities ? (
                            <p className="text-destructive-foreground px-1 text-[11px]">{form.errors.capabilities}</p>
                        ) : null}
                    </fieldset>
                    <div className="rounded-lg border p-2">
                        <div className="flex items-center gap-2 px-1 py-1">
                            <Checkbox
                                id="u17-automatic-dns"
                                checked={form.data.automaticDns}
                                onCheckedChange={(checked) => form.setData('automaticDns', checked === true)}
                            />
                            <Label htmlFor="u17-automatic-dns">Automatically configure DNS</Label>
                        </div>
                        <p className="text-muted-foreground px-7 pb-1 text-[11px]">
                            Create DNS records automatically when a new domain has one unambiguous matching credential.
                        </p>
                    </div>
                    <div className="rounded-lg border p-2">
                        <div className="flex items-center gap-2 px-1 py-1">
                            <Checkbox
                                id="u17-proxied-dns"
                                checked={form.data.proxiedDns}
                                onCheckedChange={(checked) => form.setData('proxiedDns', checked === true)}
                            />
                            <Label htmlFor="u17-proxied-dns">Proxy DNS records through Cloudflare</Label>
                        </div>
                        <p className="text-muted-foreground px-7 pb-1 text-[11px]">
                            Create new DNS records with the Cloudflare proxy on (orange cloud), so the server IP is not
                            public. Existing records keep their proxy status.
                        </p>
                    </div>
                </>
            ) : (
                <div className="bg-muted/40 rounded-lg border p-3 text-[11px] leading-5">
                    <p className="font-medium">Capability: Secrets (read-only)</p>
                    <p className="text-muted-foreground">
                        Coolify reads secrets from this provider at deployment time and writes them into the generated
                        <code className="mx-1">.env</code> file. Secret values are never stored in the Coolify
                        database.
                    </p>
                </div>
            )}
        </>
    );
}
