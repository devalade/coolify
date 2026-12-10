import { router, useForm } from '@inertiajs/react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection, StatusBadge } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import ServerShell from '@/components/server/ServerShell';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

interface Drains {
    isLogDrainNewRelicEnabled: boolean;
    logDrainNewRelicLicenseKey: string;
    logDrainNewRelicBaseUri: string;
    isLogDrainAxiomEnabled: boolean;
    logDrainAxiomDatasetName: string;
    logDrainAxiomApiKey: string;
    logDrainAxiomDomain: string;
    isLogDrainCustomEnabled: boolean;
    logDrainCustomConfig: string;
    logDrainCustomConfigParser: string;
    isLogDrainCloudwatchEnabled: boolean;
    logDrainCloudwatchRegion: string;
    logDrainCloudwatchGroup: string;
    logDrainCloudwatchStreamPrefix: string;
}

interface LogDrainsProps {
    shell: Shell;
    server: ServerSummary;
    functional: boolean;
    active: boolean;
    settings: Drains;
    canManage: boolean;
}

const statusOptions = [
    { value: 'false', label: 'Disabled' },
    { value: 'true', label: 'Enabled' },
];

export default function ServerLogDrains({ shell, server, functional, active, settings, canManage }: LogDrainsProps) {
    const form = useForm<Drains>(settings);

    const save = () => {
        form.post(`/server/${server.uuid}/log-drains`, { preserveScroll: true });
    };

    const instantSave = () => {
        router.post(`/server/${server.uuid}/log-drains/instant`, { ...form.data }, { preserveScroll: true });
    };

    const toggleType = (type: string) => {
        router.post(`/server/${server.uuid}/log-drains/type`, { type }, { preserveScroll: true });
    };

    const statusSelect = (field: keyof Drains, type: string, disabledByOther: boolean) => (
        <div className="flex flex-col gap-2">
            <Label>Status</Label>
            <Select
                value={form.data[field] ? 'true' : 'false'}
                disabled={!canManage || disabledByOther}
                onValueChange={() => toggleType(type)}
            >
                <SelectTrigger>
                    <SelectValue />
                </SelectTrigger>
                <SelectContent>
                    {statusOptions.map((option) => (
                        <SelectItem key={option.value} value={option.value}>
                            {option.label}
                        </SelectItem>
                    ))}
                </SelectContent>
            </Select>
        </div>
    );

    const text = (field: keyof Drains, label: string, placeholder = '', type = 'text', disabled = false) => (
        <div className="flex flex-col gap-2">
            <Label htmlFor={field}>{label}</Label>
            <Input
                id={field}
                type={type}
                value={String(form.data[field] ?? '')}
                placeholder={placeholder}
                disabled={!canManage || disabled || active}
                onChange={(event) => form.setData(field, event.target.value as never)}
            />
            {form.errors[field] ? <p className="text-error text-[11px]">{form.errors[field]}</p> : null}
        </div>
    );

    return (
        <ServerShell shell={shell} server={server} active="log-drains">
            <SettingsSection
                title="Log drains"
                description="Forward container logs from this server to one external destination."
                actions={
                    <StatusBadge status={active ? 'Active' : 'Not configured'} type={active ? 'success' : 'warning'} />
                }
            >
                {!functional ? (
                    <p className="text-muted-foreground text-[12px]">
                        Validate this server before configuring log drains.
                    </p>
                ) : (
                    <>
                        <p className="text-muted-foreground mb-4 text-[12px]">
                            Only one log drain can be active at a time. Disable the current destination before enabling
                            another provider.
                        </p>
                        <form
                            className="flex flex-col gap-6"
                            onSubmit={(event) => {
                                event.preventDefault();
                                save();
                            }}
                        >
                            <SettingsSection title="New Relic" description="Send logs through the New Relic Log API.">
                                <div className="grid gap-4 lg:grid-cols-3">
                                    {statusSelect(
                                        'isLogDrainNewRelicEnabled',
                                        'newrelic',
                                        form.data.isLogDrainAxiomEnabled ||
                                            form.data.isLogDrainCustomEnabled ||
                                            form.data.isLogDrainCloudwatchEnabled,
                                    )}
                                    {text('logDrainNewRelicLicenseKey', 'License key', '', 'password')}
                                    {text(
                                        'logDrainNewRelicBaseUri',
                                        'Endpoint',
                                        'https://log-api.eu.newrelic.com/log/v1',
                                    )}
                                </div>
                            </SettingsSection>

                            <SettingsSection
                                title="Axiom"
                                description="Send logs to an Axiom dataset using its ingest API."
                            >
                                <div className="mb-4 max-w-sm">
                                    {statusSelect(
                                        'isLogDrainAxiomEnabled',
                                        'axiom',
                                        form.data.isLogDrainNewRelicEnabled ||
                                            form.data.isLogDrainCustomEnabled ||
                                            form.data.isLogDrainCloudwatchEnabled,
                                    )}
                                </div>
                                <div className="grid gap-4 lg:grid-cols-3">
                                    {text('logDrainAxiomApiKey', 'API key', '', 'password')}
                                    {text('logDrainAxiomDatasetName', 'Dataset name')}
                                    {text('logDrainAxiomDomain', 'Edge domain', 'us-east-1.aws.edge.axiom.co')}
                                </div>
                            </SettingsSection>

                            <SettingsSection
                                title="Amazon CloudWatch Logs"
                                description="Send container logs directly to CloudWatch Logs using the Docker awslogs logging driver."
                            >
                                <div className="mb-4 max-w-sm">
                                    {statusSelect(
                                        'isLogDrainCloudwatchEnabled',
                                        'cloudwatch',
                                        form.data.isLogDrainNewRelicEnabled ||
                                            form.data.isLogDrainAxiomEnabled ||
                                            form.data.isLogDrainCustomEnabled,
                                    )}
                                </div>
                                <div className="grid gap-4 lg:grid-cols-3">
                                    {text('logDrainCloudwatchGroup', 'Log group', '/coolify/production')}
                                    {text('logDrainCloudwatchStreamPrefix', 'Log stream prefix', 'docker/')}
                                    {text('logDrainCloudwatchRegion', 'Region', 'us-east-1')}
                                </div>
                            </SettingsSection>

                            <SettingsSection
                                title="Custom Fluent Bit"
                                description="Provide the full Fluent Bit configuration and an optional parser configuration."
                            >
                                <div className="mb-4 max-w-sm">
                                    {statusSelect(
                                        'isLogDrainCustomEnabled',
                                        'custom',
                                        form.data.isLogDrainNewRelicEnabled ||
                                            form.data.isLogDrainAxiomEnabled ||
                                            form.data.isLogDrainCloudwatchEnabled,
                                    )}
                                </div>
                                <div className="grid gap-4 lg:grid-cols-2">
                                    <div className="flex flex-col gap-2">
                                        <Label htmlFor="logDrainCustomConfig">Fluent Bit configuration</Label>
                                        <textarea
                                            id="logDrainCustomConfig"
                                            rows={8}
                                            className="border-input bg-background w-full rounded-lg border px-3 py-2 font-mono text-[12px]"
                                            value={form.data.logDrainCustomConfig}
                                            disabled={!canManage || active}
                                            onChange={(event) =>
                                                form.setData('logDrainCustomConfig', event.target.value)
                                            }
                                        />
                                        {form.errors.logDrainCustomConfig ? (
                                            <p className="text-error text-[11px]">{form.errors.logDrainCustomConfig}</p>
                                        ) : null}
                                    </div>
                                    <div className="flex flex-col gap-2">
                                        <Label htmlFor="logDrainCustomConfigParser">Parser configuration</Label>
                                        <textarea
                                            id="logDrainCustomConfigParser"
                                            rows={8}
                                            className="border-input bg-background w-full rounded-lg border px-3 py-2 font-mono text-[12px]"
                                            value={form.data.logDrainCustomConfigParser}
                                            disabled={!canManage || active}
                                            onChange={(event) =>
                                                form.setData('logDrainCustomConfigParser', event.target.value)
                                            }
                                        />
                                        {form.errors.logDrainCustomConfigParser ? (
                                            <p className="text-error text-[11px]">
                                                {form.errors.logDrainCustomConfigParser}
                                            </p>
                                        ) : null}
                                    </div>
                                </div>
                            </SettingsSection>

                            {(form.errors as Record<string, string | undefined>).logDrain ? (
                                <p className="text-error text-[12px]">
                                    {(form.errors as Record<string, string | undefined>).logDrain}
                                </p>
                            ) : null}

                            <div className="flex items-center gap-2">
                                {canManage ? (
                                    <>
                                        <Button type="submit" disabled={form.processing}>
                                            Save
                                        </Button>
                                        {active ? (
                                            <span className="text-muted-foreground text-[11px]">
                                                Disable the active drain to change its settings.
                                            </span>
                                        ) : null}
                                    </>
                                ) : null}
                                <Button
                                    type="button"
                                    variant="outline"
                                    disabled={!canManage}
                                    onClick={() => instantSave()}
                                >
                                    Apply drain
                                </Button>
                            </div>
                        </form>
                    </>
                )}
            </SettingsSection>
        </ServerShell>
    );
}
