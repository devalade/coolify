import { router, useForm } from '@inertiajs/react';
import type { FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { BoolField, Section, SelectField, TextField } from '@/components/settings/fields';
import SettingsTabs from '@/components/settings/SettingsTabs';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';

interface Props {
    shell: Shell;
    settings: {
        autoUpdateFrequency: string;
        updateCheckFrequency: string;
        isAutoUpdateEnabled: boolean;
        dockerRegistryUrl: string;
        updateChannel: string;
        updateCustomTag: string;
        newVersionAvailable: boolean;
    };
    cloud: boolean;
}

export default function Updates({ shell, settings }: Props) {
    const form = useForm({
        autoUpdateFrequency: settings.autoUpdateFrequency,
        updateCheckFrequency: settings.updateCheckFrequency,
        isAutoUpdateEnabled: settings.isAutoUpdateEnabled,
        dockerRegistryUrl: settings.dockerRegistryUrl,
        updateChannel: settings.updateChannel,
        updateCustomTag: settings.updateCustomTag,
    });

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.patch('/settings/updates', { preserveScroll: true });
    };

    return (
        <AppShell shell={shell} title="Settings">
            <div className="flex flex-col gap-5">
                <SettingsTabs active="updates" />

                <form onSubmit={submit} className="flex flex-col gap-5">
                    <Section
                        title="Updates"
                        description="Install the latest Coolify version manually when an update is available."
                        actions={
                            <>
                                {settings.newVersionAvailable ? <Badge>New version available</Badge> : null}
                                <Button
                                    type="button"
                                    size="sm"
                                    variant="outline"
                                    onClick={() => router.post('/settings/updates/check', {}, { preserveScroll: true })}
                                >
                                    Check now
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
                            <SelectField
                                id="updates-channel"
                                label="Channel"
                                value={form.data.updateChannel}
                                helper="The versions this instance upgrades to."
                                error={form.errors.updateChannel}
                                options={[
                                    { value: 'stable', label: 'Stable' },
                                    { value: 'preview', label: 'Preview' },
                                    { value: 'nightly', label: 'Nightly' },
                                    { value: 'custom', label: 'Custom image' },
                                ]}
                                onChange={(value) => form.setData('updateChannel', value)}
                            />
                            {form.data.updateChannel === 'custom' ? (
                                <TextField
                                    id="updates-custom-tag"
                                    label="Image tag"
                                    value={form.data.updateCustomTag}
                                    placeholder="pr-1234"
                                    helper="A tag of ghcr.io/coollabsio/coolify, such as pr-1234 for the build of pull request 1234."
                                    error={form.errors.updateCustomTag}
                                    onChange={(value) => form.setData('updateCustomTag', value)}
                                />
                            ) : (
                                <div className="hidden lg:block" />
                            )}
                            {form.data.updateChannel === 'nightly' ? (
                                <Alert variant="destructive" className="lg:col-span-2">
                                    <AlertTitle>Nightly builds can break this instance</AlertTitle>
                                    <AlertDescription>
                                        Nightly builds are untested builds of the next version. Back up first and use
                                        nightly only on an instance you can rebuild.
                                    </AlertDescription>
                                </Alert>
                            ) : null}
                            <SelectField
                                id="updates-registry"
                                label="Docker registry"
                                value={form.data.dockerRegistryUrl}
                                error={form.errors.dockerRegistryUrl}
                                options={[
                                    { value: 'docker.io', label: 'Docker Hub (docker.io)' },
                                    { value: 'ghcr.io', label: 'GitHub (ghcr.io)' },
                                ]}
                                onChange={(value) => form.setData('dockerRegistryUrl', value)}
                            />
                            <TextField
                                id="updates-check-frequency"
                                label="Update check frequency"
                                value={form.data.updateCheckFrequency}
                                helper="Cron expression, or @hourly, @daily, @weekly, @monthly, @yearly."
                                error={form.errors.updateCheckFrequency}
                                onChange={(value) => form.setData('updateCheckFrequency', value)}
                            />
                            <BoolField
                                id="updates-auto"
                                label="Auto update"
                                value={form.data.isAutoUpdateEnabled}
                                onChange={(value) => form.setData('isAutoUpdateEnabled', value)}
                            />
                            <TextField
                                id="updates-auto-frequency"
                                label="Auto update frequency"
                                value={form.data.autoUpdateFrequency}
                                helper="Cron expression, or @hourly, @daily, @weekly, @monthly, @yearly."
                                error={form.errors.autoUpdateFrequency}
                                onChange={(value) => form.setData('autoUpdateFrequency', value)}
                            />
                        </div>
                    </Section>
                </form>
            </div>
        </AppShell>
    );
}
