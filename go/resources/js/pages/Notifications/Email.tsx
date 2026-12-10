import { router, useForm } from '@inertiajs/react';
import { useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import EventGrid, { type NotificationEventGroup } from '@/components/notifications/EventGrid';
import NotificationTabs from '@/components/notifications/NotificationTabs';
import { CheckField, Section, SelectField, TextField } from '@/components/settings/fields';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';

interface Preset {
    key: string;
    label: string;
    host: string;
    port: number;
    encryption: string;
    username?: string;
}

interface Props {
    shell: Shell;
    canUpdate: boolean;
    cloud: boolean;
    useInstanceSettings: boolean;
    activeProvider: 'none' | 'smtp' | 'resend';
    smtp: {
        serverName: string;
        fromAddress: string;
        fromName: string;
        host: string;
        port: string;
        encryption: string;
        username: string;
        passwordSet: boolean;
        timeout: string;
        ehloDomain: string;
        servers: { id: string; name: string }[];
        savedServers: number;
        providerPresets: Preset[];
    };
    resend: { apiKeySet: boolean; fromAddress: string; fromName: string };
    events: NotificationEventGroup[];
    commitDetails: boolean;
    testEmail: string;
    sendTestReason: string;
}

/** The email channel of a team: the instance mailer or the team's own SMTP or Resend. */
export default function Email({
    shell,
    canUpdate,
    cloud,
    useInstanceSettings,
    activeProvider,
    smtp,
    resend,
    events,
    commitDetails,
    testEmail,
    sendTestReason,
}: Props) {
    const form = useForm({
        provider: activeProvider === 'none' ? 'none' : (activeProvider as string),
        select: false,
        newServer: false,
        smtpServerName: smtp.serverName,
        smtpFromAddress: smtp.fromAddress,
        smtpFromName: smtp.fromName,
        smtpHost: smtp.host,
        smtpPort: smtp.port,
        smtpEncryption: smtp.encryption,
        smtpUsername: smtp.username,
        smtpPassword: '',
        smtpTimeout: smtp.timeout,
        smtpEhloDomain: smtp.ehloDomain,
        resendApiKey: '',
        resendFromAddress: resend.fromAddress,
        resendFromName: resend.fromName,
        clear: [] as string[],
    });
    const data = form.data;
    const [testTo, setTestTo] = useState(testEmail);
    const [newName, setNewName] = useState(smtp.serverName);
    const [commit, setCommit] = useState(commitDetails);

    const save = (select: boolean) => {
        form.transform((payload) => ({ ...payload, select }));
        form.patch('/notifications/email', { preserveScroll: true });
    };
    const submit = (event: FormEvent) => {
        event.preventDefault();
        save(false);
    };
    const applyPreset = (key: string) => {
        const preset = smtp.providerPresets.find((item) => item.key === key);
        if (preset === undefined) {
            return;
        }
        form.setData((current) => ({
            ...current,
            smtpHost: preset.host,
            smtpPort: String(preset.port),
            smtpEncryption: preset.encryption,
            smtpUsername: preset.username ?? current.smtpUsername,
        }));
    };
    const startNewServer = () => {
        form.setData((current) => ({
            ...current,
            newServer: true,
            smtpServerName: 'New server',
            smtpFromAddress: '',
            smtpFromName: '',
            smtpHost: '',
            smtpPort: '587',
            smtpEncryption: 'starttls',
            smtpUsername: '',
            smtpPassword: '',
            smtpTimeout: '',
            smtpEhloDomain: '',
        }));
    };
    const toggleClear = (key: string, clear: boolean) => {
        form.setData('clear', clear ? [...data.clear, key] : data.clear.filter((item) => item !== key));
    };

    const isSmtp = data.provider === 'smtp';
    const isResend = data.provider === 'resend';
    const providerLabel: Record<string, string> = { none: 'None', smtp: 'SMTP', resend: 'Resend' };

    return (
        <AppShell shell={shell} title="Notifications">
            <div className="flex flex-col gap-5">
                <NotificationTabs active="email" />

                <Section
                    title="Email delivery"
                    description="Who sends the team's notification email."
                    actions={
                        <>
                            <Badge variant={sendTestReason === '' ? 'default' : 'secondary'}>
                                {useInstanceSettings
                                    ? cloud
                                        ? 'Hosted email service'
                                        : 'System-wide settings'
                                    : activeProvider === 'none'
                                      ? 'Not configured'
                                      : `Using ${providerLabel[activeProvider]}`}
                            </Badge>
                            <Button
                                type="button"
                                size="sm"
                                variant="outline"
                                disabled={sendTestReason !== ''}
                                title={sendTestReason || undefined}
                                onClick={() =>
                                    router.post(
                                        '/notifications/email/test',
                                        { email: testTo },
                                        { preserveScroll: true },
                                    )
                                }
                            >
                                Send test
                            </Button>
                        </>
                    }
                >
                    <div className="grid gap-4 lg:grid-cols-2">
                        <SelectField
                            id="email-service"
                            label="Email service"
                            value={String(useInstanceSettings)}
                            disabled={!canUpdate}
                            options={[
                                {
                                    value: 'true',
                                    label: cloud ? 'Use hosted email service' : 'Use system-wide settings',
                                },
                                { value: 'false', label: 'Use team email settings' },
                            ]}
                            onChange={(value) =>
                                router.patch(
                                    '/notifications/email/service',
                                    { useInstance: value === 'true' },
                                    { preserveScroll: true },
                                )
                            }
                        />
                        <TextField
                            id="email-test-to"
                            label="Send the test to"
                            type="email"
                            value={testTo}
                            disabled={!canUpdate}
                            onChange={setTestTo}
                            helper={sendTestReason || 'The test goes out with the saved settings.'}
                        />
                    </div>
                </Section>

                {!useInstanceSettings ? (
                    <form onSubmit={submit} className="flex flex-col gap-5">
                        <Section
                            title="Email provider"
                            description="Only one provider sends email. Select a provider to see its settings."
                        >
                            <div className="grid gap-4 lg:grid-cols-2">
                                <SelectField
                                    id="email-provider"
                                    label="Provider"
                                    value={data.provider}
                                    disabled={!canUpdate}
                                    error={form.errors.provider}
                                    options={[
                                        { value: 'none', label: 'None' },
                                        { value: 'smtp', label: 'SMTP' },
                                        { value: 'resend', label: 'Resend' },
                                    ]}
                                    onChange={(value) => {
                                        form.setData('provider', value);
                                        form.transform((payload) => ({ ...payload, provider: value, select: true }));
                                        form.patch('/notifications/email', { preserveScroll: true });
                                    }}
                                />
                                {data.provider !== activeProvider ? (
                                    <p className="text-muted-foreground self-end text-[12px]">
                                        Not active yet.{' '}
                                        {data.provider === 'none'
                                            ? 'Save to stop sending email.'
                                            : `Enter the ${providerLabel[data.provider]} settings and save.`}
                                        {activeProvider === 'none'
                                            ? ' Until then, the team does not get email notifications.'
                                            : ` Until then, Coolify sends email with ${providerLabel[activeProvider]}.`}
                                    </p>
                                ) : null}
                            </div>
                        </Section>

                        {isSmtp ? (
                            <Section
                                title="SMTP server"
                                actions={
                                    canUpdate ? (
                                        <>
                                            {smtp.savedServers > 0 && !data.newServer ? (
                                                <select
                                                    aria-label="Switch SMTP server"
                                                    className="border-input h-8 rounded-md border bg-transparent px-2 text-xs"
                                                    value="active"
                                                    onChange={(event) => {
                                                        if (event.target.value !== 'active') {
                                                            router.post(
                                                                '/notifications/email/servers/switch',
                                                                { id: event.target.value },
                                                                { preserveScroll: true },
                                                            );
                                                        }
                                                    }}
                                                >
                                                    {smtp.servers.map((server) => (
                                                        <option key={server.id} value={server.id}>
                                                            {server.id === 'active'
                                                                ? `${server.name} (in use)`
                                                                : server.name}
                                                        </option>
                                                    ))}
                                                </select>
                                            ) : null}
                                            <Button type="button" size="sm" variant="outline" onClick={startNewServer}>
                                                Add server
                                            </Button>
                                        </>
                                    ) : null
                                }
                                footer={
                                    canUpdate ? (
                                        <Button type="submit" size="sm" disabled={form.processing}>
                                            {data.newServer ? 'Save new server' : 'Save'}
                                        </Button>
                                    ) : undefined
                                }
                            >
                                <fieldset disabled={!canUpdate} className="grid gap-4 lg:grid-cols-2">
                                    <TextField
                                        id="smtp-name"
                                        label="Server name"
                                        value={data.smtpServerName}
                                        error={form.errors.smtpServerName}
                                        onChange={(value) => form.setData('smtpServerName', value)}
                                    />
                                    <SelectField
                                        id="smtp-preset"
                                        label="Provider preset"
                                        value=""
                                        helper="Fills the host, port and encryption."
                                        options={[
                                            { value: '', label: 'Choose a provider' },
                                            ...smtp.providerPresets.map((item) => ({
                                                value: item.key,
                                                label: item.label,
                                            })),
                                        ]}
                                        onChange={applyPreset}
                                    />
                                    <TextField
                                        id="smtp-from-name"
                                        label="From name"
                                        value={data.smtpFromName}
                                        helper="Name shown in email from this server."
                                        error={form.errors.smtpFromName}
                                        onChange={(value) => form.setData('smtpFromName', value)}
                                    />
                                    <TextField
                                        id="smtp-from-address"
                                        label="From address"
                                        value={data.smtpFromAddress}
                                        placeholder="noreply@example.com"
                                        helper="It must be on a domain that this server can send from."
                                        error={form.errors.smtpFromAddress}
                                        onChange={(value) => form.setData('smtpFromAddress', value)}
                                    />
                                    <TextField
                                        id="smtp-host"
                                        label="Host"
                                        value={data.smtpHost}
                                        placeholder="smtp.mailgun.org"
                                        error={form.errors.smtpHost}
                                        onChange={(value) => form.setData('smtpHost', value)}
                                    />
                                    <TextField
                                        id="smtp-port"
                                        label="Port"
                                        value={data.smtpPort}
                                        placeholder="587"
                                        error={form.errors.smtpPort}
                                        onChange={(value) => form.setData('smtpPort', value)}
                                    />
                                    <SelectField
                                        id="smtp-encryption"
                                        label="Encryption"
                                        value={data.smtpEncryption}
                                        error={form.errors.smtpEncryption}
                                        options={[
                                            { value: 'starttls', label: 'StartTLS' },
                                            { value: 'tls', label: 'TLS / SSL' },
                                            { value: 'none', label: 'None' },
                                        ]}
                                        onChange={(value) => form.setData('smtpEncryption', value)}
                                    />
                                    <TextField
                                        id="smtp-timeout"
                                        label="Timeout (seconds)"
                                        value={data.smtpTimeout}
                                        error={form.errors.smtpTimeout}
                                        onChange={(value) => form.setData('smtpTimeout', value)}
                                    />
                                    <TextField
                                        id="smtp-username"
                                        label="Username"
                                        value={data.smtpUsername}
                                        autoComplete="off"
                                        error={form.errors.smtpUsername}
                                        onChange={(value) => form.setData('smtpUsername', value)}
                                    />
                                    {canUpdate ? (
                                        <div className="grid content-start gap-2">
                                            <TextField
                                                id="smtp-password"
                                                label="Password"
                                                type="password"
                                                autoComplete="new-password"
                                                value={data.smtpPassword}
                                                placeholder={
                                                    smtp.passwordSet && !data.newServer
                                                        ? 'Configured. Leave blank to keep it.'
                                                        : ''
                                                }
                                                error={form.errors.smtpPassword}
                                                onChange={(value) => form.setData('smtpPassword', value)}
                                            />
                                            {smtp.passwordSet && !data.newServer ? (
                                                <CheckField
                                                    id="smtp-password-clear"
                                                    label="Remove the saved password"
                                                    checked={data.clear.includes('smtpPassword')}
                                                    onChange={(value) => toggleClear('smtpPassword', value)}
                                                />
                                            ) : null}
                                        </div>
                                    ) : (
                                        <TextField
                                            id="smtp-password"
                                            label="Password"
                                            value="Hidden (only admins can view)"
                                            disabled
                                            onChange={() => undefined}
                                        />
                                    )}
                                    <TextField
                                        id="smtp-ehlo"
                                        label="EHLO domain"
                                        className="lg:col-span-2"
                                        value={data.smtpEhloDomain}
                                        placeholder="coolify.example.com"
                                        helper="Fully qualified domain sent in the SMTP EHLO command. Uses the system default when empty."
                                        error={form.errors.smtpEhloDomain}
                                        onChange={(value) => form.setData('smtpEhloDomain', value)}
                                    />
                                </fieldset>
                                {canUpdate && !data.newServer ? (
                                    <div className="mt-4 flex flex-wrap items-end gap-2 border-t pt-4">
                                        <TextField
                                            id="smtp-rename"
                                            label="Rename server in use"
                                            className="w-64"
                                            value={newName}
                                            onChange={setNewName}
                                        />
                                        <Button
                                            type="button"
                                            size="sm"
                                            variant="outline"
                                            onClick={() =>
                                                router.post(
                                                    '/notifications/email/servers/rename',
                                                    { name: newName },
                                                    { preserveScroll: true },
                                                )
                                            }
                                        >
                                            Rename
                                        </Button>
                                        {smtp.savedServers > 0 ? (
                                            <Button
                                                type="button"
                                                size="sm"
                                                variant="destructive"
                                                onClick={() =>
                                                    router.delete('/notifications/email/servers', {
                                                        preserveScroll: true,
                                                    })
                                                }
                                            >
                                                Delete this server
                                            </Button>
                                        ) : null}
                                    </div>
                                ) : null}
                            </Section>
                        ) : null}

                        {isResend ? (
                            <Section
                                title="Resend"
                                footer={
                                    canUpdate ? (
                                        <Button type="submit" size="sm" disabled={form.processing}>
                                            Save
                                        </Button>
                                    ) : undefined
                                }
                            >
                                <fieldset disabled={!canUpdate} className="grid gap-4 lg:grid-cols-2">
                                    {canUpdate ? (
                                        <div className="grid content-start gap-2 lg:col-span-2">
                                            <TextField
                                                id="resend-key"
                                                label="Resend API key"
                                                type="password"
                                                autoComplete="new-password"
                                                value={data.resendApiKey}
                                                placeholder={
                                                    resend.apiKeySet ? 'Configured. Leave blank to keep it.' : 're_...'
                                                }
                                                error={form.errors.resendApiKey}
                                                onChange={(value) => form.setData('resendApiKey', value)}
                                            />
                                            {resend.apiKeySet ? (
                                                <CheckField
                                                    id="resend-key-clear"
                                                    label="Remove the saved API key"
                                                    checked={data.clear.includes('resendApiKey')}
                                                    onChange={(value) => toggleClear('resendApiKey', value)}
                                                />
                                            ) : null}
                                        </div>
                                    ) : (
                                        <TextField
                                            id="resend-key"
                                            label="Resend API key"
                                            className="lg:col-span-2"
                                            value="Hidden (only admins can view)"
                                            disabled
                                            onChange={() => undefined}
                                        />
                                    )}
                                    <TextField
                                        id="resend-from-name"
                                        label="From name"
                                        value={data.resendFromName}
                                        helper="Name shown in email from Resend."
                                        error={form.errors.resendFromName}
                                        onChange={(value) => form.setData('resendFromName', value)}
                                    />
                                    <TextField
                                        id="resend-from-address"
                                        label="From address"
                                        value={data.resendFromAddress}
                                        helper="It must be on a domain verified in Resend."
                                        error={form.errors.resendFromAddress}
                                        onChange={(value) => form.setData('resendFromAddress', value)}
                                    />
                                </fieldset>
                            </Section>
                        ) : null}
                    </form>
                ) : null}

                <EventGrid channel="email" groups={events} canUpdate={canUpdate} />

                <Section title="Deployment emails">
                    <div className={canUpdate ? undefined : 'pointer-events-none opacity-70'}>
                        <CheckField
                            id="email-commit-details"
                            label="Include commit details in deployment emails"
                            helper="Adds the commit SHA, branch, and commit message to deployment success and failure emails."
                            checked={commit}
                            onChange={(value) => {
                                setCommit(value);
                                router.post(
                                    '/notifications/email/events/deployment_commit_details',
                                    { enabled: value },
                                    { preserveScroll: true, onError: () => setCommit(!value) },
                                );
                            }}
                        />
                    </div>
                </Section>
            </div>
        </AppShell>
    );
}
