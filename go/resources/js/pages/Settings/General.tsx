import { router, useForm, usePage } from '@inertiajs/react';
import type { FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { Section, SelectField, TextField } from '@/components/settings/fields';
import SettingsTabs from '@/components/settings/SettingsTabs';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';

interface Props {
    shell: Shell;
    settings: {
        fqdn: string;
        isDashboardForceHttpsEnabled: boolean;
        instanceName: string;
        publicIpv4: string;
        publicIpv6: string;
        instanceTimezone: string;
        devHelperVersion: string;
    };
    timezones: string[];
    isDev: boolean;
    helperVersion: string;
}

interface DomainConflict {
    domain: string;
    resourceName: string;
    resourceType: string;
    message: string;
}

interface GeneralForm {
    fqdn: string;
    isDashboardForceHttpsEnabled: boolean;
    instanceName: string;
    publicIpv4: string;
    publicIpv6: string;
    instanceTimezone: string;
    devHelperVersion: string;
    forceSaveDomains: boolean;
}

export default function General({ shell, settings, timezones, isDev, helperVersion }: Props) {
    const flash = usePage().flash as { domainConflicts?: DomainConflict[] } | undefined;
    const conflicts = flash?.domainConflicts ?? [];
    const form = useForm<GeneralForm>({ ...settings, forceSaveDomains: false });

    const save = (force: boolean) => {
        form.transform((data) => ({ ...data, forceSaveDomains: force }));
        form.patch('/settings', { preserveScroll: true });
    };
    const submit = (event: FormEvent) => {
        event.preventDefault();
        save(false);
    };

    return (
        <AppShell shell={shell} title="Settings">
            <div className="flex flex-col gap-5">
                <SettingsTabs active="general" />

                <form onSubmit={submit} className="flex flex-col gap-5">
                    {conflicts.length > 0 ? (
                        <Alert variant="destructive">
                            <AlertTitle>Domain conflicts detected</AlertTitle>
                            <AlertDescription>
                                <ul className="list-disc pl-4">
                                    {conflicts.map((conflict) => (
                                        <li key={`${conflict.domain}-${conflict.resourceName}`}>{conflict.message}</li>
                                    ))}
                                </ul>
                                <p>
                                    The instance domain will conflict with existing resources. SSL certificates might
                                    not work and routing becomes unpredictable.
                                </p>
                                <div className="flex gap-2 pt-1">
                                    <Button type="button" size="sm" variant="destructive" onClick={() => save(true)}>
                                        Use this domain anyway
                                    </Button>
                                    <Button type="button" size="sm" variant="outline" onClick={() => router.reload()}>
                                        Cancel
                                    </Button>
                                </div>
                            </AlertDescription>
                        </Alert>
                    ) : null}

                    <Section
                        title="General"
                        footer={
                            <Button type="submit" size="sm" disabled={form.processing}>
                                Save
                            </Button>
                        }
                    >
                        <div className="grid gap-4 lg:grid-cols-2">
                            <TextField
                                id="settings-fqdn"
                                label="URL"
                                className={form.data.fqdn.toLowerCase().startsWith('https://') ? '' : 'lg:col-span-2'}
                                value={form.data.fqdn}
                                placeholder="https://coolify.yourdomain.com"
                                helper="Enter the full URL of the instance, for example https://dashboard.example.com. Include https:// to secure the dashboard with HTTPS."
                                error={form.errors.fqdn}
                                onChange={(value) => form.setData('fqdn', value)}
                            />
                            {form.data.fqdn.toLowerCase().startsWith('https://') ? (
                                <SelectField
                                    id="settings-force-https"
                                    label="Redirect HTTP to HTTPS"
                                    value={String(form.data.isDashboardForceHttpsEnabled)}
                                    helper="Disable only when Cloudflare Tunnel or another proxy connects to Coolify over HTTP."
                                    options={[
                                        { value: 'true', label: 'Enabled' },
                                        { value: 'false', label: 'Disabled' },
                                    ]}
                                    onChange={(value) => form.setData('isDashboardForceHttpsEnabled', value === 'true')}
                                />
                            ) : null}
                            <TextField
                                id="settings-name"
                                label="Name"
                                value={form.data.instanceName}
                                placeholder="Coolify"
                                helper="Custom name for this Coolify instance."
                                error={form.errors.instanceName}
                                onChange={(value) => form.setData('instanceName', value)}
                            />
                            <SelectField
                                id="settings-timezone"
                                label="Instance timezone"
                                value={form.data.instanceTimezone}
                                helper="Timezone used for update checks and the automatic update schedule."
                                error={form.errors.instanceTimezone}
                                options={timezones.map((zone) => ({ value: zone, label: zone }))}
                                onChange={(value) => form.setData('instanceTimezone', value)}
                            />
                        </div>
                    </Section>

                    <Section
                        title="Network addresses"
                        actions={
                            <Button
                                type="button"
                                size="sm"
                                variant="outline"
                                onClick={() => router.post('/settings/detect-ips', {}, { preserveScroll: true })}
                            >
                                Detect
                            </Button>
                        }
                    >
                        <div className="grid gap-4 lg:grid-cols-2">
                            <TextField
                                id="settings-ipv4"
                                label="Instance public IPv4"
                                value={form.data.publicIpv4}
                                placeholder="1.2.3.4"
                                helper="Coolify detects this address on start only when the field is empty. Detect looks it up again and saves it."
                                error={form.errors.publicIpv4}
                                autoComplete="off"
                                onChange={(value) => form.setData('publicIpv4', value)}
                            />
                            <TextField
                                id="settings-ipv6"
                                label="Instance public IPv6"
                                value={form.data.publicIpv6}
                                placeholder="2001:db8::1"
                                error={form.errors.publicIpv6}
                                autoComplete="off"
                                onChange={(value) => form.setData('publicIpv6', value)}
                            />
                        </div>
                    </Section>

                    {isDev ? (
                        <Section title="Development helper">
                            <TextField
                                id="settings-dev-helper"
                                label="Version override"
                                value={form.data.devHelperVersion}
                                placeholder={helperVersion}
                                helper={`Override the default coolify-helper image version. Leave empty to use ${helperVersion}.`}
                                error={form.errors.devHelperVersion}
                                onChange={(value) => form.setData('devHelperVersion', value)}
                            />
                        </Section>
                    ) : null}
                </form>
            </div>
        </AppShell>
    );
}
