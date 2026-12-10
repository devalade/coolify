import { router, useForm } from '@inertiajs/react';
import type { FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { BoolField, CheckField, Section, TextField } from '@/components/settings/fields';
import SettingsTabs from '@/components/settings/SettingsTabs';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';

interface Provider {
    provider: string;
    label: string;
    enabled: boolean;
    clientId: string;
    clientSecretSet: boolean;
    redirectUri: string;
    defaultRedirectUri: string;
    tenant: string;
    baseUrl: string;
    customLabel: string;
    scopes: string;
    allowRegistration: boolean;
    autoJoinRootTeam: boolean;
    requireEmailVerified: boolean;
    usePkce: boolean;
    clockSkewSeconds: number;
}

interface Props {
    shell: Shell;
    providers: Provider[];
    selectedProvider: string;
    disableRegistrationWhenOauthEnabled: boolean;
}

const BASE_URL_PROVIDERS = ['authentik', 'clerk', 'zitadel', 'infomaniak', 'oidc'];

function ProviderCard({ provider }: { provider: Provider }) {
    const form = useForm({
        enabled: provider.enabled,
        toggle: false,
        clientId: provider.clientId,
        clientSecret: '',
        redirectUri: provider.redirectUri,
        tenant: provider.tenant,
        baseUrl: provider.baseUrl,
        customLabel: provider.customLabel,
        scopes: provider.scopes,
        allowRegistration: provider.allowRegistration,
        autoJoinRootTeam: provider.autoJoinRootTeam,
        requireEmailVerified: provider.requireEmailVerified,
        usePkce: provider.usePkce,
        clockSkewSeconds: provider.clockSkewSeconds,
    });
    const url = `/settings/oauth/${provider.provider}`;
    const isOidc = provider.provider === 'oidc';

    const save = (toggle: boolean, enabled: boolean) => {
        form.transform((data) => ({ ...data, toggle, enabled }));
        form.patch(url, { preserveScroll: true });
    };
    const submit = (event: FormEvent) => {
        event.preventDefault();
        save(false, form.data.enabled);
    };

    return (
        <form onSubmit={submit} id={`provider-${provider.provider}`}>
            <Section
                title={provider.label}
                actions={
                    <>
                        <Badge variant={provider.enabled ? 'default' : 'secondary'}>
                            {provider.enabled ? 'Enabled' : 'Disabled'}
                        </Badge>
                        <Button
                            type="button"
                            size="sm"
                            variant="outline"
                            disabled={form.processing}
                            onClick={() => save(true, !provider.enabled)}
                        >
                            {provider.enabled ? 'Disable' : 'Enable'}
                        </Button>
                    </>
                }
                footer={
                    <Button type="submit" size="sm" disabled={form.processing}>
                        Save
                    </Button>
                }
            >
                <div className="grid gap-4 lg:grid-cols-2">
                    <TextField
                        id={`${provider.provider}-client-id`}
                        label="Client ID"
                        value={form.data.clientId}
                        error={form.errors.clientId}
                        autoComplete="off"
                        onChange={(value) => form.setData('clientId', value)}
                    />
                    <TextField
                        id={`${provider.provider}-client-secret`}
                        label="Client secret"
                        type="password"
                        value={form.data.clientSecret}
                        placeholder={provider.clientSecretSet ? 'Configured. Leave blank to keep it.' : ''}
                        error={form.errors.clientSecret}
                        autoComplete="new-password"
                        onChange={(value) => form.setData('clientSecret', value)}
                    />
                    <TextField
                        id={`${provider.provider}-redirect`}
                        label="Redirect URI"
                        className="lg:col-span-2"
                        value={form.data.redirectUri}
                        placeholder={provider.defaultRedirectUri}
                        helper={`Must end with /auth/${provider.provider}/callback. Leave blank to use ${provider.defaultRedirectUri}.`}
                        error={form.errors.redirectUri}
                        onChange={(value) => form.setData('redirectUri', value)}
                    />
                    {provider.provider === 'azure' ? (
                        <TextField
                            id="azure-tenant"
                            label="Tenant"
                            value={form.data.tenant}
                            error={form.errors.tenant}
                            onChange={(value) => form.setData('tenant', value)}
                        />
                    ) : null}
                    {BASE_URL_PROVIDERS.includes(provider.provider) ? (
                        <TextField
                            id={`${provider.provider}-base-url`}
                            label="Base URL"
                            value={form.data.baseUrl}
                            placeholder="https://auth.example.com"
                            error={form.errors.baseUrl}
                            onChange={(value) => form.setData('baseUrl', value)}
                        />
                    ) : null}
                    {isOidc ? (
                        <>
                            <TextField
                                id="oidc-label"
                                label="Button label"
                                value={form.data.customLabel}
                                placeholder="Sign in with company SSO"
                                error={form.errors.customLabel}
                                onChange={(value) => form.setData('customLabel', value)}
                            />
                            <TextField
                                id="oidc-scopes"
                                label="Scopes"
                                value={form.data.scopes}
                                error={form.errors.scopes}
                                onChange={(value) => form.setData('scopes', value)}
                            />
                            <TextField
                                id="oidc-skew"
                                label="Clock skew (seconds)"
                                type="number"
                                value={String(form.data.clockSkewSeconds)}
                                helper="From 0 to 600."
                                error={form.errors.clockSkewSeconds}
                                onChange={(value) => form.setData('clockSkewSeconds', Number(value))}
                            />
                            <div className="grid content-start gap-3">
                                <CheckField
                                    id="oidc-pkce"
                                    label="Use PKCE"
                                    checked={form.data.usePkce}
                                    onChange={(value) => form.setData('usePkce', value)}
                                />
                                <CheckField
                                    id="oidc-verified"
                                    label="Require verified email"
                                    checked={form.data.requireEmailVerified}
                                    onChange={(value) => form.setData('requireEmailVerified', value)}
                                />
                            </div>
                        </>
                    ) : null}
                    <div className="grid content-start gap-3 lg:col-span-2">
                        <CheckField
                            id={`${provider.provider}-registration`}
                            label="Allow new accounts"
                            helper="Let people who sign in with this provider create an account."
                            checked={form.data.allowRegistration}
                            onChange={(value) => form.setData('allowRegistration', value)}
                        />
                        <CheckField
                            id={`${provider.provider}-auto-join`}
                            label="Join the root team"
                            helper="Add new accounts from this provider to the root team."
                            checked={form.data.autoJoinRootTeam}
                            onChange={(value) => form.setData('autoJoinRootTeam', value)}
                        />
                    </div>
                </div>
            </Section>
        </form>
    );
}

export default function Oauth({ shell, providers, selectedProvider, disableRegistrationWhenOauthEnabled }: Props) {
    const visible = selectedProvider === '' ? providers : providers.filter((p) => p.provider === selectedProvider);

    return (
        <AppShell shell={shell} title="Settings">
            <div className="flex flex-col gap-5">
                <SettingsTabs active="oauth" />

                <Section title="Registration policy">
                    <BoolField
                        id="oauth-disable-registration"
                        label="Password registration with OAuth"
                        value={disableRegistrationWhenOauthEnabled}
                        labels={['Disable when OAuth is enabled', 'Allow password registration']}
                        onChange={(value) =>
                            router.patch(
                                '/settings/oauth',
                                { disableRegistrationWhenOauthEnabled: value },
                                { preserveScroll: true },
                            )
                        }
                    />
                </Section>

                {selectedProvider !== '' ? (
                    <Button variant="link" size="sm" className="w-fit" onClick={() => router.visit('/settings/oauth')}>
                        Show all providers
                    </Button>
                ) : null}

                {visible.map((provider) => (
                    <ProviderCard
                        key={`${provider.provider}-${provider.enabled}-${provider.clientSecretSet}`}
                        provider={provider}
                    />
                ))}
            </div>
        </AppShell>
    );
}
