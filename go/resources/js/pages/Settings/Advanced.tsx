import { router, useForm } from '@inertiajs/react';
import type { FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { BoolField, Section, SelectField, TextAreaField, TextField, type Option } from '@/components/settings/fields';
import SettingsTabs from '@/components/settings/SettingsTabs';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';

interface Props {
    shell: Shell;
    settings: {
        isRegistrationEnabled: boolean;
        disableRegistrationWhenOauthEnabled: boolean;
        doNotTrack: boolean;
        isDnsValidationEnabled: boolean;
        customDnsServers: string;
        isApiEnabled: boolean;
        allowedIps: string;
        isSponsorshipPopupEnabled: boolean;
        disableTwoStepConfirmation: boolean;
        isPasskeyEnabled: boolean;
        isMcpServerEnabled: boolean;
        webhookAllowedInternalHosts: string;
        webhookAllowLocalhost: boolean;
        domainConnectKeyConfigured: boolean;
        avatarStorage: string;
        imageCdnUrl: string;
        fileDownloadStorage: string;
        serverValidationRateLimitSeconds: number;
        serverValidationMaxFailuresPerIp: number;
        serverValidationMaxFailuresPerTeam: number;
    };
    storageOptions: Option[];
    cloud: boolean;
    mcpUrl: string;
}

export default function Advanced({ shell, settings, storageOptions, cloud, mcpUrl }: Props) {
    const { domainConnectKeyConfigured, ...fields } = settings;
    const form = useForm({ ...fields, domainConnectPrivateKey: '' });
    const data = form.data;

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.patch('/settings/advanced', { preserveScroll: true });
    };

    // The PHP page saves each switch of this section as it changes, and the e2e setup relies on it.
    const saveSwitch = (
        name:
            | 'isRegistrationEnabled'
            | 'disableRegistrationWhenOauthEnabled'
            | 'disableTwoStepConfirmation'
            | 'isPasskeyEnabled'
            | 'isApiEnabled'
            | 'isMcpServerEnabled',
        value: boolean,
    ) => {
        form.setData(name, value);
        form.transform((current) => ({ ...current, [name]: value }));
        form.patch('/settings/advanced', {
            preserveScroll: true,
            onFinish: () => form.transform((current) => current),
        });
    };

    const apiOpen =
        data.isApiEnabled &&
        (data.allowedIps.trim() === '' || data.allowedIps.split(',').some((entry) => entry.trim() === '0.0.0.0'));

    return (
        <AppShell shell={shell} title="Settings">
            <div className="flex flex-col gap-5">
                <SettingsTabs active="advanced" />

                <form onSubmit={submit} className="flex flex-col gap-5">
                    <Section title="Access and API">
                        <div className="grid gap-4 lg:grid-cols-2">
                            <BoolField
                                id="adv-registration"
                                label="Registration"
                                value={data.isRegistrationEnabled}
                                labels={['Anyone can register', 'Registration disabled']}
                                helper="Allow users to create their own account. When disabled, only administrators can create accounts."
                                onChange={(value) => saveSwitch('isRegistrationEnabled', value)}
                            />
                            <BoolField
                                id="adv-oauth-registration"
                                label="Password registration with OAuth"
                                value={data.disableRegistrationWhenOauthEnabled}
                                labels={['Disable when OAuth is enabled', 'Allow password registration']}
                                helper="Hide password registration whenever at least one OAuth provider is enabled."
                                onChange={(value) => saveSwitch('disableRegistrationWhenOauthEnabled', value)}
                            />
                            <BoolField
                                id="adv-two-step"
                                label="Destructive action confirmation"
                                value={data.disableTwoStepConfirmation}
                                labels={['Skip two-step confirmation', 'Require two-step confirmation']}
                                helper="Choose whether destructive actions require password and text confirmation."
                                onChange={(value) => saveSwitch('disableTwoStepConfirmation', value)}
                            />
                            <BoolField
                                id="adv-passkeys"
                                label="Passkeys"
                                value={data.isPasskeyEnabled}
                                helper="Let users sign in with a passkey. Passkeys need an HTTPS instance URL."
                                onChange={(value) => saveSwitch('isPasskeyEnabled', value)}
                            />
                            <BoolField
                                id="adv-api"
                                label="API access"
                                value={data.isApiEnabled}
                                helper="Allow authenticated requests to the Coolify REST API. This does not control the MCP server."
                                onChange={(value) => saveSwitch('isApiEnabled', value)}
                            />
                            <BoolField
                                id="adv-mcp"
                                label="MCP server"
                                value={data.isMcpServerEnabled}
                                helper="Expose the authenticated Streamable HTTP endpoint at /mcp."
                                onChange={(value) => saveSwitch('isMcpServerEnabled', value)}
                            />
                            <TextField
                                id="adv-allowed-ips"
                                label="Allowed IPs"
                                className="lg:col-span-2"
                                value={data.allowedIps}
                                placeholder="192.168.1.100, 10.0.0.0/8"
                                helper="Applies to the REST API and the MCP endpoint. Comma-separated IPs or CIDR ranges. Empty or 0.0.0.0 allows all sources."
                                error={form.errors.allowedIps}
                                onChange={(value) => form.setData('allowedIps', value)}
                            />
                        </div>
                        {apiOpen ? (
                            <Alert className="mt-4">
                                <AlertTitle>API access is open to every source</AlertTitle>
                                <AlertDescription>
                                    Restrict the allowlist before using API access on a public production instance.
                                </AlertDescription>
                            </Alert>
                        ) : null}
                        {data.isMcpServerEnabled ? (
                            <Alert className="mt-4">
                                <AlertTitle>MCP endpoint</AlertTitle>
                                <AlertDescription>
                                    <code>{mcpUrl}</code>
                                    <span>Authenticate with a bearer token from Keys &amp; Tokens, API Tokens.</span>
                                </AlertDescription>
                            </Alert>
                        ) : null}
                    </Section>

                    <Section
                        title="Network"
                        description="Domain validation and the internal targets that outbound requests may reach."
                    >
                        <div className="grid gap-4 lg:grid-cols-2">
                            <BoolField
                                id="adv-dns-validation"
                                label="DNS validation"
                                value={data.isDnsValidationEnabled}
                                helper="Validate custom domains before deployment."
                                onChange={(value) => form.setData('isDnsValidationEnabled', value)}
                            />
                            <TextField
                                id="adv-dns-servers"
                                label="Custom DNS servers"
                                value={data.customDnsServers}
                                placeholder="1.1.1.1, 8.8.8.8"
                                helper="Comma-separated resolvers. Leave empty to use system defaults."
                                error={form.errors.customDnsServers}
                                onChange={(value) => form.setData('customDnsServers', value)}
                            />
                            <TextAreaField
                                id="adv-webhook-hosts"
                                label="Allowed internal targets"
                                className="lg:col-span-2"
                                value={data.webhookAllowedInternalHosts}
                                placeholder="hooks.company.local, 10.50.0.0/16"
                                helper="Hostnames, IPs, or CIDR ranges separated by commas or new lines."
                                error={form.errors.webhookAllowedInternalHosts}
                                onChange={(value) => form.setData('webhookAllowedInternalHosts', value)}
                            />
                            <BoolField
                                id="adv-localhost"
                                label="Localhost targets"
                                value={data.webhookAllowLocalhost}
                                labels={['Allowed', 'Blocked']}
                                helper="Loopback targets must also be present in the allowlist."
                                onChange={(value) => form.setData('webhookAllowLocalhost', value)}
                            />
                        </div>
                    </Section>

                    {cloud ? (
                        <Section title="Coolify Cloud">
                            <div className="grid gap-4 lg:grid-cols-3">
                                <TextAreaField
                                    id="adv-domain-connect"
                                    label="Domain Connect private key (PEM)"
                                    className="lg:col-span-3"
                                    value={data.domainConnectPrivateKey}
                                    placeholder="-----BEGIN PRIVATE KEY-----"
                                    helper="Paste a PEM private key to set or rotate. Leave blank to keep the existing key."
                                    error={form.errors.domainConnectPrivateKey}
                                    onChange={(value) => form.setData('domainConnectPrivateKey', value)}
                                />
                                {domainConnectKeyConfigured ? (
                                    <div className="flex items-center gap-2 lg:col-span-3">
                                        <Badge variant="secondary">Key configured</Badge>
                                        <Button
                                            type="button"
                                            size="sm"
                                            variant="destructive"
                                            onClick={() => router.post('/settings/advanced/domain-connect/clear', {})}
                                        >
                                            Remove key
                                        </Button>
                                    </div>
                                ) : null}
                                <TextField
                                    id="adv-rate-window"
                                    label="Rate limit window (seconds)"
                                    type="number"
                                    value={String(data.serverValidationRateLimitSeconds)}
                                    helper="From 60 to 86400 seconds."
                                    error={form.errors.serverValidationRateLimitSeconds}
                                    onChange={(value) =>
                                        form.setData('serverValidationRateLimitSeconds', Number(value))
                                    }
                                />
                                <TextField
                                    id="adv-max-ip"
                                    label="Max failed validations per IP"
                                    type="number"
                                    value={String(data.serverValidationMaxFailuresPerIp)}
                                    helper="From 1 to 1000."
                                    error={form.errors.serverValidationMaxFailuresPerIp}
                                    onChange={(value) =>
                                        form.setData('serverValidationMaxFailuresPerIp', Number(value))
                                    }
                                />
                                <TextField
                                    id="adv-max-team"
                                    label="Max failed validations per team"
                                    type="number"
                                    value={String(data.serverValidationMaxFailuresPerTeam)}
                                    helper="From 1 to 10000."
                                    error={form.errors.serverValidationMaxFailuresPerTeam}
                                    onChange={(value) =>
                                        form.setData('serverValidationMaxFailuresPerTeam', Number(value))
                                    }
                                />
                            </div>
                        </Section>
                    ) : null}

                    <Section title="Interface and telemetry">
                        <div className="grid gap-4 lg:grid-cols-2">
                            <BoolField
                                id="adv-telemetry"
                                label="Anonymous telemetry"
                                value={!data.doNotTrack}
                                helper="Control installation counting and error reports."
                                onChange={(value) => form.setData('doNotTrack', !value)}
                            />
                            <BoolField
                                id="adv-sponsorship"
                                label="Sponsorship reminders"
                                value={data.isSponsorshipPopupEnabled}
                                helper="Show the monthly project sponsorship reminder."
                                onChange={(value) => form.setData('isSponsorshipPopupEnabled', value)}
                            />
                        </div>
                    </Section>

                    <Section
                        title="Storage"
                        description="Where Coolify stores uploaded images and how users download files."
                        footer={
                            <Button type="submit" size="sm" disabled={form.processing}>
                                Save
                            </Button>
                        }
                    >
                        <div className="grid gap-4 lg:grid-cols-2">
                            <SelectField
                                id="adv-avatar-storage"
                                label="Image storage"
                                value={data.avatarStorage}
                                helper="Where compressed profile pictures and project icons are stored."
                                options={[{ value: 'local', label: 'Local storage' }, ...storageOptions]}
                                onChange={(value) => form.setData('avatarStorage', value)}
                            />
                            <TextField
                                id="adv-image-cdn"
                                label="Image CDN URL"
                                value={data.imageCdnUrl}
                                placeholder="https://images.example.com"
                                helper="Optional public URL that serves images stored on S3. Leave empty to serve them through Coolify."
                                error={form.errors.imageCdnUrl}
                                onChange={(value) => form.setData('imageCdnUrl', value)}
                            />
                            <SelectField
                                id="adv-file-download"
                                label="File download method"
                                value={data.fileDownloadStorage}
                                helper="Selecting an S3 storage adds a lifecycle rule that deletes download objects after 1 day."
                                options={[{ value: 'stream', label: 'Stream through Coolify' }, ...storageOptions]}
                                onChange={(value) => form.setData('fileDownloadStorage', value)}
                            />
                            {storageOptions.length === 0 ? (
                                <Alert>
                                    <AlertTitle>No usable S3 storage configured</AlertTitle>
                                    <AlertDescription>
                                        Add and test an S3-compatible storage under Storages before selecting it here.
                                    </AlertDescription>
                                </Alert>
                            ) : null}
                        </div>
                    </Section>
                </form>
            </div>
        </AppShell>
    );
}
