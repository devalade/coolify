import { router, useForm } from '@inertiajs/react';
import { useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { CheckField, Section, SelectField, TextField } from '@/components/settings/fields';
import SettingsTabs from '@/components/settings/SettingsTabs';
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
    notification: { fromAddress: string; fromName: string };
    testEmailAddress: string;
}

export default function Email({ shell, activeProvider, smtp, resend, notification, testEmailAddress }: Props) {
    const form = useForm({
        emailProvider: (activeProvider === 'none' ? 'smtp' : activeProvider) as string,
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
        notificationFromAddress: notification.fromAddress,
        notificationFromName: notification.fromName,
    });
    const data = form.data;
    const [testTo, setTestTo] = useState(testEmailAddress);
    const [testSender, setTestSender] = useState(false);
    const [newName, setNewName] = useState(smtp.serverName);

    const save = (select: boolean) => {
        form.transform((payload) => ({ ...payload, select }));
        form.patch('/settings/email', { preserveScroll: true });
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

    const isSmtp = data.emailProvider === 'smtp';
    const isResend = data.emailProvider === 'resend';

    return (
        <AppShell shell={shell} title="Settings">
            <div className="flex flex-col gap-5">
                <SettingsTabs active="email" />

                <form onSubmit={submit} className="flex flex-col gap-5">
                    <Section
                        title="Transactional email"
                        description="Password resets, invitations and other messages Coolify sends itself."
                        actions={
                            <Badge variant={activeProvider === 'none' ? 'secondary' : 'default'}>
                                {activeProvider === 'none' ? 'Not configured' : `Using ${activeProvider.toUpperCase()}`}
                            </Badge>
                        }
                    >
                        <div className="grid gap-4 lg:grid-cols-2">
                            <SelectField
                                id="email-provider"
                                label="Provider"
                                value={data.emailProvider}
                                error={form.errors.emailProvider}
                                options={[
                                    { value: 'none', label: 'Disabled' },
                                    { value: 'smtp', label: 'SMTP server' },
                                    { value: 'resend', label: 'Resend' },
                                ]}
                                onChange={(value) => {
                                    form.setData('emailProvider', value);
                                    if (value === 'none') {
                                        form.transform((payload) => ({
                                            ...payload,
                                            emailProvider: 'none',
                                            select: true,
                                        }));
                                        form.patch('/settings/email', { preserveScroll: true });
                                    }
                                }}
                            />
                        </div>
                    </Section>

                    {isSmtp ? (
                        <Section
                            title="SMTP server"
                            actions={
                                <>
                                    {smtp.savedServers > 0 ? (
                                        <select
                                            aria-label="Switch SMTP server"
                                            className="border-input h-8 rounded-md border bg-transparent px-2 text-xs"
                                            value="active"
                                            onChange={(event) => {
                                                if (event.target.value !== 'active') {
                                                    router.post(
                                                        '/settings/email/servers/switch',
                                                        { id: event.target.value },
                                                        { preserveScroll: true },
                                                    );
                                                }
                                            }}
                                        >
                                            {smtp.servers.map((server) => (
                                                <option key={server.id} value={server.id}>
                                                    {server.id === 'active' ? `${server.name} (in use)` : server.name}
                                                </option>
                                            ))}
                                        </select>
                                    ) : null}
                                    <Button type="button" size="sm" variant="outline" onClick={startNewServer}>
                                        Add server
                                    </Button>
                                </>
                            }
                            footer={
                                <Button type="submit" size="sm" disabled={form.processing}>
                                    {data.newServer ? 'Save new server' : 'Save'}
                                </Button>
                            }
                        >
                            <div className="grid gap-4 lg:grid-cols-2">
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
                                        ...smtp.providerPresets.map((item) => ({ value: item.key, label: item.label })),
                                    ]}
                                    onChange={applyPreset}
                                />
                                <TextField
                                    id="smtp-from-address"
                                    label="From address"
                                    value={data.smtpFromAddress}
                                    placeholder="noreply@example.com"
                                    error={form.errors.smtpFromAddress}
                                    onChange={(value) => form.setData('smtpFromAddress', value)}
                                />
                                <TextField
                                    id="smtp-from-name"
                                    label="From name"
                                    value={data.smtpFromName}
                                    placeholder="Coolify"
                                    error={form.errors.smtpFromName}
                                    onChange={(value) => form.setData('smtpFromName', value)}
                                />
                                <TextField
                                    id="smtp-host"
                                    label="Host"
                                    value={data.smtpHost}
                                    placeholder="smtp.example.com"
                                    error={form.errors.smtpHost}
                                    onChange={(value) => form.setData('smtpHost', value)}
                                />
                                <TextField
                                    id="smtp-port"
                                    label="Port"
                                    value={data.smtpPort}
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
                                        { value: 'tls', label: 'TLS' },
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
                                    error={form.errors.smtpUsername}
                                    autoComplete="off"
                                    onChange={(value) => form.setData('smtpUsername', value)}
                                />
                                <TextField
                                    id="smtp-password"
                                    label="Password"
                                    type="password"
                                    value={data.smtpPassword}
                                    placeholder={
                                        smtp.passwordSet && !data.newServer ? 'Configured. Leave blank to keep it.' : ''
                                    }
                                    error={form.errors.smtpPassword}
                                    autoComplete="new-password"
                                    onChange={(value) => form.setData('smtpPassword', value)}
                                />
                                <TextField
                                    id="smtp-ehlo"
                                    label="EHLO domain"
                                    className="lg:col-span-2"
                                    value={data.smtpEhloDomain}
                                    placeholder="coolify.example.com"
                                    error={form.errors.smtpEhloDomain}
                                    onChange={(value) => form.setData('smtpEhloDomain', value)}
                                />
                            </div>
                            {!data.newServer ? (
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
                                                '/settings/email/servers/rename',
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
                                                router.delete('/settings/email/servers', { preserveScroll: true })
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
                                <Button type="submit" size="sm" disabled={form.processing}>
                                    Save
                                </Button>
                            }
                        >
                            <div className="grid gap-4 lg:grid-cols-2">
                                <TextField
                                    id="resend-key"
                                    label="API key"
                                    type="password"
                                    className="lg:col-span-2"
                                    value={data.resendApiKey}
                                    placeholder={resend.apiKeySet ? 'Configured. Leave blank to keep it.' : 're_...'}
                                    error={form.errors.resendApiKey}
                                    autoComplete="new-password"
                                    onChange={(value) => form.setData('resendApiKey', value)}
                                />
                                <TextField
                                    id="resend-from-address"
                                    label="From address"
                                    value={data.resendFromAddress}
                                    error={form.errors.resendFromAddress}
                                    onChange={(value) => form.setData('resendFromAddress', value)}
                                />
                                <TextField
                                    id="resend-from-name"
                                    label="From name"
                                    value={data.resendFromName}
                                    error={form.errors.resendFromName}
                                    onChange={(value) => form.setData('resendFromName', value)}
                                />
                            </div>
                        </Section>
                    ) : null}

                    <Section
                        title="Notification sender"
                        description="Optional sender for notification emails. Leave empty to use the provider sender."
                        footer={
                            <Button type="submit" size="sm" disabled={form.processing}>
                                Save
                            </Button>
                        }
                    >
                        <div className="grid gap-4 lg:grid-cols-2">
                            <TextField
                                id="notification-from-address"
                                label="From address"
                                value={data.notificationFromAddress}
                                error={form.errors.notificationFromAddress}
                                onChange={(value) => form.setData('notificationFromAddress', value)}
                            />
                            <TextField
                                id="notification-from-name"
                                label="From name"
                                value={data.notificationFromName}
                                error={form.errors.notificationFromName}
                                onChange={(value) => form.setData('notificationFromName', value)}
                            />
                        </div>
                    </Section>
                </form>

                <Section
                    title="Send a test email"
                    description="Sends with the saved settings. Save first if you changed anything."
                    footer={
                        <Button
                            type="button"
                            size="sm"
                            disabled={activeProvider === 'none'}
                            onClick={() =>
                                router.post(
                                    '/settings/email/test',
                                    { email: testTo, usesNotificationSender: testSender },
                                    { preserveScroll: true },
                                )
                            }
                        >
                            Send test email
                        </Button>
                    }
                >
                    <div className="grid gap-4 lg:grid-cols-2">
                        <TextField id="test-email" label="Send to" type="email" value={testTo} onChange={setTestTo} />
                        <div className="self-end">
                            <CheckField
                                id="test-notification-sender"
                                label="Use the notification sender"
                                checked={testSender}
                                onChange={setTestSender}
                            />
                        </div>
                    </div>
                </Section>
            </div>
        </AppShell>
    );
}
