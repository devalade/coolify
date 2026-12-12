import { useForm, router, Link } from '@inertiajs/react';
import { Network, RefreshCw } from 'lucide-react';
import { useEffect, useState } from 'react';
import { toast } from '@ui-sdk/react/toast';

import { SettingsSection, StatusBadge } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U14ServerShell from '@/components/server/U14ServerShell';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import type { Shell } from '@/components/app-shell/types';

interface ProxyProps {
    shell: Shell;
    server: ServerSummary;
    canManage: boolean;
    isFunctional: boolean;
    proxyType: string;
    status: string;
    pendingRestart: string;
    configurationPath: string;
    hasStoredConfiguration: boolean;
    generateExactLabels: boolean;
    redirectEnabled: boolean;
    redirectUrl: string;
    certificateResolver: string;
    customErrorPage: string;
    isSwarm: boolean;
    traefikCurrentVersion: string;
    traefikLatestVersion: string;
    traefikOutdated: boolean;
    traefikNewerBranch: string;
    traefikLatestNewerVersion: string;
    traefikUnpinned: boolean;
    outdatedCaddyImage: string;
}

const textareaClass =
    'border-input dark:bg-input/30 flex w-full rounded-md border bg-transparent px-3 py-2 font-mono text-xs shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]';

export default function ServerProxy(props: ProxyProps) {
    const { shell, server, canManage, isFunctional, proxyType } = props;
    const editable = proxyType === 'TRAEFIK' || proxyType === 'CADDY';
    const [loadingConfiguration, setLoadingConfiguration] = useState(false);
    const [configurationError, setConfigurationError] = useState('');
    const [redirectEnabled, setRedirectEnabled] = useState(props.redirectEnabled);
    const [savingSettings, setSavingSettings] = useState(false);

    const form = useForm({
        configuration: '',
        redirect_url: props.redirectUrl,
        certificate_resolver: props.certificateResolver,
        custom_error_page: props.customErrorPage,
    });

    const loadConfiguration = () => {
        if (!canManage || !isFunctional || !editable) {
            return;
        }
        setLoadingConfiguration(true);
        setConfigurationError('');
        void fetch(`/server/${server.uuid}/proxy/configuration`, { headers: { Accept: 'application/json' } })
            .then(async (response) => {
                const body = (await response.json()) as { configuration?: string; message?: string };
                if (!response.ok) {
                    throw new Error(body.message ?? 'The proxy configuration could not be loaded.');
                }
                form.setData('configuration', body.configuration ?? '');
            })
            .catch((error: unknown) => {
                setConfigurationError(
                    error instanceof Error ? error.message : 'The proxy configuration could not be loaded.',
                );
            })
            .finally(() => setLoadingConfiguration(false));
    };

    useEffect(loadConfiguration, [server.uuid, canManage, isFunctional, editable]);

    const save = () => {
        form.post(`/server/${server.uuid}/proxy`, {
            preserveScroll: true,
            onSuccess: () => {
                toast.success('Proxy configuration saved.');
                router.reload({ only: ['status', 'pendingRestart', 'redirectEnabled', 'redirectUrl'] });
            },
            onError: () => toast.error('The proxy configuration was not saved. Check the highlighted fields.'),
        });
    };

    const instantSave = (field: string, value: string) => {
        setSavingSettings(true);
        router.post(
            `/server/${server.uuid}/proxy/settings`,
            { [field]: value },
            {
                preserveScroll: true,
                preserveState: true,
                onSuccess: () => toast.success('Settings saved.'),
                onError: () => toast.error('The setting was not saved.'),
                onFinish: () => setSavingSettings(false),
            },
        );
    };

    const action = (url: string, data: Record<string, string> = {}) => {
        router.post(`/server/${server.uuid}${url}`, data, {
            preserveScroll: true,
            onError: () => toast.error('The action could not be completed.'),
        });
    };

    const switchProxy = (type: string) => {
        if (type === proxyType) {
            return;
        }
        action('/proxy/switch', { type });
    };

    return (
        <U14ServerShell
            shell={shell}
            server={server}
            active="proxy"
            activeSub="configuration"
            actions={
                <div className="flex flex-wrap items-center gap-2">
                    {props.proxyType !== 'NONE' && proxyType !== '' ? (
                        <>
                            <Link
                                href={`/server/${server.uuid}/proxy/dynamic`}
                                className="bg-card hover:bg-accent rounded-lg border px-3 py-1.5 text-[12px] font-medium"
                            >
                                Dynamic configurations
                            </Link>
                            <Link
                                href={`/server/${server.uuid}/proxy/certificates`}
                                className="bg-card hover:bg-accent rounded-lg border px-3 py-1.5 text-[12px] font-medium"
                            >
                                TLS certificates
                            </Link>
                        </>
                    ) : null}
                </div>
            }
        >
            {!isFunctional ? (
                <SettingsSection title="Proxy" description="Configure the reverse proxy for this server.">
                    <EmptyState
                        title="Server validation required"
                        description="Validate this server before configuring its proxy."
                    />
                </SettingsSection>
            ) : proxyType === '' ? (
                <SettingsSection
                    title="Proxy configuration"
                    description="Choose the reverse proxy implementation for this server."
                >
                    <ProxyChooser canManage={canManage} onChoose={switchProxy} />
                </SettingsSection>
            ) : proxyType === 'NONE' ? (
                <SettingsSection
                    title="Custom proxy"
                    description="Coolify will not manage a reverse proxy for this server."
                >
                    <p className="bg-muted/50 text-muted-foreground rounded-lg border px-3 py-2 text-[12px]">
                        Custom proxy selected. Configure and operate the proxy outside Coolify.
                    </p>
                    {canManage ? (
                        <div className="mt-4">
                            <ProxyChooser canManage={canManage} onChoose={switchProxy} />
                        </div>
                    ) : null}
                </SettingsSection>
            ) : (
                <>
                    <SettingsSection
                        title="Proxy configuration"
                        description="Configure the reverse proxy and request handling for this server."
                        actions={
                            <div className="flex flex-wrap items-center gap-2">
                                <StatusBadge
                                    status={
                                        props.status === 'running'
                                            ? 'Running'
                                            : props.status === 'starting'
                                              ? 'Starting'
                                              : 'Stopped'
                                    }
                                    type={props.status === 'running' ? 'success' : 'warning'}
                                />
                                {props.status === 'running' ? (
                                    <Button
                                        type="button"
                                        variant="outline"
                                        size="sm"
                                        disabled={!canManage}
                                        onClick={() => action('/proxy/restart')}
                                    >
                                        <RefreshCw aria-hidden="true" className="size-3.5" />
                                        Restart proxy
                                    </Button>
                                ) : null}
                                <Button
                                    type="button"
                                    variant="outline"
                                    size="sm"
                                    disabled={!canManage || props.status === 'running'}
                                    title={
                                        props.status === 'running'
                                            ? 'The running proxy must be stopped before switching.'
                                            : undefined
                                    }
                                    onClick={() => action('/proxy/switch', { type: '' })}
                                >
                                    Switch proxy
                                </Button>
                            </div>
                        }
                    >
                        {props.pendingRestart === 'certificates' ? (
                            <Callout type="warning" title="Restart required">
                                Restart the proxy to apply TLS certificate changes.
                            </Callout>
                        ) : props.pendingRestart === 'settings' ? (
                            <Callout type="warning" title="Your configuration changed, please restart the proxy.">
                                <Button
                                    type="button"
                                    size="sm"
                                    className="mt-2"
                                    disabled={!canManage}
                                    onClick={() => action('/proxy/restart')}
                                >
                                    Restart proxy
                                </Button>
                            </Callout>
                        ) : (
                            <div className="flex items-start gap-3">
                                <span className="bg-muted text-muted-foreground flex size-9 shrink-0 items-center justify-center rounded-lg border">
                                    <Network aria-hidden="true" className="size-4" />
                                </span>
                                <div>
                                    <p className="text-[13px] font-medium">{proxyTitle(proxyType)}</p>
                                    <p className="text-muted-foreground mt-1 text-[12px]">
                                        Saved and running configuration are synchronized.
                                    </p>
                                </div>
                            </div>
                        )}
                    </SettingsSection>

                    <SettingsSection
                        title="Routing behavior"
                        description="Control generated labels and requests that do not match a running resource."
                        actions={
                            <Button type="button" onClick={save} disabled={!canManage || form.processing}>
                                Save
                            </Button>
                        }
                    >
                        <div className="grid gap-4 lg:grid-cols-2">
                            <div className="flex flex-col gap-1.5">
                                <Label htmlFor="generateExactLabels">Generated labels</Label>
                                <Select
                                    value={props.generateExactLabels ? '1' : '0'}
                                    disabled={!canManage || savingSettings}
                                    onValueChange={(value) => {
                                        if (value !== null) {
                                            instantSave('generate_exact_labels', value);
                                        }
                                    }}
                                >
                                    <SelectTrigger id="generateExactLabels" className="w-full">
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="0">Labels for all supported proxies</SelectItem>
                                        <SelectItem value="1">Labels for the active proxy only</SelectItem>
                                    </SelectContent>
                                </Select>
                                <p className="text-muted-foreground text-[11px]">
                                    All supported proxies keeps routing working after a proxy switch; the active proxy
                                    only generates fewer labels, but every resource must be redeployed after a switch.
                                </p>
                            </div>

                            <div className="flex flex-col gap-1.5">
                                <Label htmlFor="redirectEnabled">Unknown requests</Label>
                                <Select
                                    value={redirectEnabled ? '1' : '0'}
                                    disabled={!canManage || savingSettings}
                                    onValueChange={(value) => {
                                        if (value === null) {
                                            return;
                                        }
                                        setRedirectEnabled(value === '1');
                                        instantSave('redirect_enabled', value);
                                    }}
                                >
                                    <SelectTrigger id="redirectEnabled" className="w-full">
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="0">Return the default 503 response</SelectItem>
                                        <SelectItem value="1">Use custom request handling</SelectItem>
                                    </SelectContent>
                                </Select>
                                <p className="text-muted-foreground text-[11px]">
                                    Control the 503 response for unknown hosts and stopped services. Custom request
                                    handling shows an error page or redirects to a URL.
                                </p>
                            </div>

                            {redirectEnabled ? (
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="redirectUrl">Redirect URL</Label>
                                    <Input
                                        id="redirectUrl"
                                        placeholder="https://app.coolify.io"
                                        value={form.data.redirect_url}
                                        onChange={(event) => form.setData('redirect_url', event.target.value)}
                                        disabled={!canManage}
                                    />
                                    {form.errors.redirect_url ? (
                                        <p className="text-destructive text-xs">{form.errors.redirect_url}</p>
                                    ) : (
                                        <p className="text-muted-foreground text-[11px]">
                                            Leave empty to return a 503 response instead of redirecting.
                                        </p>
                                    )}
                                </div>
                            ) : null}

                            {proxyType === 'TRAEFIK' ? (
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="certificateResolver">Certificate resolver</Label>
                                    <Input
                                        id="certificateResolver"
                                        placeholder="letsencrypt"
                                        value={form.data.certificate_resolver}
                                        onChange={(event) => form.setData('certificate_resolver', event.target.value)}
                                        disabled={!canManage}
                                    />
                                    {form.errors.certificate_resolver ? (
                                        <p className="text-destructive text-xs">{form.errors.certificate_resolver}</p>
                                    ) : (
                                        <p className="text-muted-foreground text-[11px]">
                                            Traefik certificate resolver for generated HTTPS routes. Leave empty if
                                            Traefik uses your own certificates. Redeploy resources to apply the change.
                                        </p>
                                    )}
                                </div>
                            ) : null}
                        </div>

                        {redirectEnabled && !props.isSwarm ? (
                            <div className="mt-4 flex flex-col gap-2">
                                <Label htmlFor="customErrorPage">Custom error page (HTML)</Label>
                                <textarea
                                    id="customErrorPage"
                                    rows={10}
                                    spellCheck={false}
                                    placeholder="Leave empty to use the Coolify default error page."
                                    value={form.data.custom_error_page}
                                    onChange={(event) => form.setData('custom_error_page', event.target.value)}
                                    disabled={!canManage}
                                    className={textareaClass}
                                />
                                {form.errors.custom_error_page ? (
                                    <p className="text-destructive text-xs">{form.errors.custom_error_page}</p>
                                ) : (
                                    <p className="text-muted-foreground text-[11px]">
                                        One self-contained HTML file (max 1024 KB) with inline CSS and images. Visitors
                                        see it with a 503 status for unknown domains and for stopped, deploying or
                                        unhealthy resources. A Redirect URL takes priority over this page.
                                    </p>
                                )}
                                {canManage ? (
                                    <div>
                                        <Button
                                            type="button"
                                            variant="outline"
                                            size="sm"
                                            onClick={() => action('/proxy/reset-error-page')}
                                        >
                                            Reset to default
                                        </Button>
                                    </div>
                                ) : null}
                            </div>
                        ) : null}
                    </SettingsSection>

                    <SettingsSection
                        title={proxyTitle(proxyType) + ' configuration'}
                        description="Edit the generated proxy compose configuration used on this server."
                        actions={
                            canManage ? (
                                <div className="flex flex-wrap items-center gap-2">
                                    <Button type="button" variant="outline" size="sm" onClick={loadConfiguration}>
                                        Reload
                                    </Button>
                                    <Button
                                        type="button"
                                        variant="outline"
                                        size="sm"
                                        onClick={() => action('/proxy/reset')}
                                    >
                                        Reset configuration
                                    </Button>
                                    <Button type="button" size="sm" onClick={save} disabled={form.processing}>
                                        Save
                                    </Button>
                                </div>
                            ) : null
                        }
                    >
                        {proxyType === 'TRAEFIK' && props.traefikUnpinned ? (
                            <Callout type="warning" title="Unpinned Traefik version">
                                The proxy uses the <code className="font-mono">latest</code> tag. Pin{' '}
                                <code className="font-mono">traefik:{props.traefikLatestVersion}</code> for predictable
                                updates.
                            </Callout>
                        ) : null}
                        {proxyType === 'TRAEFIK' && props.traefikOutdated ? (
                            <Callout type="warning" title="Traefik patch update available">
                                The proxy uses v{props.traefikCurrentVersion.replace(/^v/, '')}. The latest patch for
                                this branch is {props.traefikLatestVersion}.
                            </Callout>
                        ) : null}
                        {proxyType === 'TRAEFIK' && props.traefikNewerBranch ? (
                            <Callout type="info" title="New Traefik minor version available">
                                {props.traefikNewerBranch} is available (latest patch: {props.traefikLatestNewerVersion}
                                ). Review the Traefik changelog before upgrading.
                            </Callout>
                        ) : null}
                        {proxyType === 'CADDY' && props.outdatedCaddyImage ? (
                            <Callout type="warning" title="The saved Caddy image is outdated">
                                {props.outdatedCaddyImage} is older than the recommended Caddy image. Update the image
                                in the configuration below.
                            </Callout>
                        ) : null}

                        {!canManage ? (
                            <p className="text-muted-foreground text-[12px]">
                                You do not have permission to view the proxy configuration.
                            </p>
                        ) : loadingConfiguration ? (
                            <p className="text-muted-foreground text-[12px]">Loading proxy configuration…</p>
                        ) : configurationError ? (
                            <Callout type="error" title="The proxy configuration could not be loaded">
                                {configurationError}
                            </Callout>
                        ) : (
                            <div className="mt-2 flex flex-col gap-2">
                                <Label htmlFor="proxyConfiguration">
                                    Configuration file · {props.configurationPath}
                                </Label>
                                <textarea
                                    id="proxyConfiguration"
                                    rows={30}
                                    spellCheck={false}
                                    value={form.data.configuration}
                                    onChange={(event) => form.setData('configuration', event.target.value)}
                                    className={textareaClass}
                                />
                                {form.errors.configuration ? (
                                    <p className="text-destructive text-xs">{form.errors.configuration}</p>
                                ) : null}
                            </div>
                        )}
                    </SettingsSection>
                </>
            )}
        </U14ServerShell>
    );
}

function ProxyChooser({ canManage, onChoose }: { canManage: boolean; onChoose: (type: string) => void }) {
    if (!canManage) {
        return (
            <Callout type="error" title="Insufficient permissions">
                You do not have permission to select a proxy for this server.
            </Callout>
        );
    }

    return (
        <div className="grid gap-3 lg:grid-cols-3">
            {[
                { value: 'NONE', title: 'Custom', description: 'Manage the proxy outside Coolify.' },
                { value: 'TRAEFIK', title: 'Traefik', description: 'Use the default Coolify proxy.' },
                { value: 'CADDY', title: 'Caddy', description: 'Use the Coolify Caddy integration.' },
            ].map((option) => (
                <button
                    key={option.value}
                    type="button"
                    onClick={() => onChoose(option.value)}
                    className="hover:bg-accent rounded-lg p-4 text-left ring-1 ring-border transition-colors"
                >
                    <p className="text-[13px] font-medium">{option.title}</p>
                    <p className="text-muted-foreground mt-1 text-[12px] leading-5">{option.description}</p>
                </button>
            ))}
        </div>
    );
}

function Callout({
    type,
    title,
    children,
}: {
    type: 'warning' | 'info' | 'error';
    title: string;
    children?: React.ReactNode;
}) {
    return (
        <div
            role="note"
            className={
                type === 'error'
                    ? 'border-error/30 bg-error/5 rounded-lg border px-3 py-2'
                    : type === 'info'
                      ? 'rounded-lg border bg-sky-500/5 px-3 py-2'
                      : 'border-warning/30 bg-warning/5 rounded-lg border px-3 py-2'
            }
        >
            <p className="text-[12px] font-medium">{title}</p>
            {children ? <div className="text-muted-foreground mt-1 text-[12px]">{children}</div> : null}
        </div>
    );
}

function EmptyState({ title, description }: { title: string; description: string }) {
    return (
        <div className="flex min-h-32 flex-col items-center justify-center gap-1 rounded-lg border border-dashed px-6 text-center">
            <p className="text-[13px] font-medium">{title}</p>
            <p className="text-muted-foreground max-w-md text-[12px]">{description}</p>
        </div>
    );
}

function proxyTitle(proxyType: string): string {
    switch (proxyType) {
        case 'TRAEFIK':
            return 'Traefik';
        case 'CADDY':
            return 'Caddy';
        case 'NGINX':
            return 'Nginx';
        default:
            return 'Proxy';
    }
}
