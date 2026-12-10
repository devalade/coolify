import { router, useForm } from '@inertiajs/react';
import type { FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import EventGrid, { type NotificationEventGroup } from '@/components/notifications/EventGrid';
import NotificationTabs from '@/components/notifications/NotificationTabs';
import { BoolField, CheckField, Section, TextField } from '@/components/settings/fields';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';

interface Props {
    shell: Shell;
    channel: {
        key: string;
        label: string;
        description: string;
        enabled: boolean;
        canUpdate: boolean;
        hasPing: boolean;
        ping: boolean;
    };
    fields: { key: string; label: string; helper: string; required: boolean; set: boolean }[];
    events: NotificationEventGroup[];
    threads?: Record<string, string>;
}

interface ChannelForm {
    enabled: boolean;
    values: Record<string, string>;
    clear: string[];
    ping: boolean | null;
    threads: Record<string, string>;
}

/** One notification channel: Discord, Telegram, Slack, Pushover, or webhook. */
export default function Channel({ shell, channel, fields, events, threads }: Props) {
    const form = useForm<ChannelForm>({
        enabled: channel.enabled,
        values: Object.fromEntries(fields.map((field) => [field.key, ''])),
        clear: [],
        ping: channel.hasPing ? channel.ping : null,
        threads: threads ?? {},
    });
    const url = `/notifications/${channel.key}`;
    const errors = form.errors as Record<string, string | undefined>;

    const save = (enabled: boolean) => {
        form.transform((payload) => ({ ...payload, enabled }));
        form.patch(url, {
            preserveScroll: true,
            onSuccess: () => {
                form.setData((current) => ({
                    ...current,
                    enabled,
                    values: Object.fromEntries(fields.map((field) => [field.key, ''])),
                    clear: [],
                }));
            },
        });
    };
    const submit = (event: FormEvent) => {
        event.preventDefault();
        save(form.data.enabled);
    };
    const toggleClear = (key: string, clear: boolean) => {
        form.setData('clear', clear ? [...form.data.clear, key] : form.data.clear.filter((item) => item !== key));
    };
    const threadEvents = events.flatMap((group) => group.events.filter((event) => event.enabled));

    return (
        <AppShell shell={shell} title="Notifications">
            <div className="flex flex-col gap-5">
                <NotificationTabs active={channel.key} />

                <form onSubmit={submit} className="flex flex-col gap-5">
                    <Section
                        title={channel.label}
                        description={channel.description}
                        actions={
                            <>
                                <Badge variant={channel.enabled ? 'default' : 'secondary'}>
                                    {channel.enabled ? 'Enabled' : 'Disabled'}
                                </Badge>
                                {channel.canUpdate ? (
                                    <Button
                                        type="button"
                                        size="sm"
                                        variant={channel.enabled ? 'outline' : 'default'}
                                        disabled={form.processing}
                                        onClick={() => save(!channel.enabled)}
                                    >
                                        {channel.enabled ? 'Disable' : 'Enable'}
                                    </Button>
                                ) : null}
                                {channel.canUpdate ? (
                                    <Button
                                        type="button"
                                        size="sm"
                                        variant="outline"
                                        disabled={!channel.enabled}
                                        onClick={() => router.post(`${url}/test`, {}, { preserveScroll: true })}
                                    >
                                        Send test
                                    </Button>
                                ) : null}
                            </>
                        }
                        footer={
                            channel.canUpdate ? (
                                <Button type="submit" size="sm" disabled={form.processing}>
                                    Save
                                </Button>
                            ) : undefined
                        }
                    >
                        <div className="grid gap-4 lg:grid-cols-2">
                            {channel.hasPing && channel.canUpdate ? (
                                <BoolField
                                    id="channel-ping"
                                    label="Critical event mention"
                                    helper="Mention @here when a critical event occurs."
                                    labels={['Mention @here', 'Do not mention']}
                                    value={form.data.ping === true}
                                    onChange={(value) => form.setData('ping', value)}
                                    className="lg:col-span-2"
                                />
                            ) : null}
                            {channel.canUpdate
                                ? fields.map((field) => (
                                      <div key={field.key} className="grid content-start gap-2">
                                          <TextField
                                              id={`channel-${field.key}`}
                                              label={field.label}
                                              type="password"
                                              autoComplete="new-password"
                                              value={form.data.values[field.key] ?? ''}
                                              placeholder={field.set ? 'Configured. Leave blank to keep it.' : ''}
                                              helper={field.helper}
                                              error={errors[field.key]}
                                              onChange={(value) =>
                                                  form.setData('values', { ...form.data.values, [field.key]: value })
                                              }
                                          />
                                          {field.set ? (
                                              <CheckField
                                                  id={`channel-clear-${field.key}`}
                                                  label="Remove the saved value"
                                                  checked={form.data.clear.includes(field.key)}
                                                  onChange={(value) => toggleClear(field.key, value)}
                                              />
                                          ) : null}
                                      </div>
                                  ))
                                : fields.map((field) => (
                                      <TextField
                                          key={field.key}
                                          id={`channel-${field.key}`}
                                          label={field.label}
                                          value="Hidden (only admins can view)"
                                          disabled
                                          onChange={() => undefined}
                                      />
                                  ))}
                        </div>
                    </Section>
                </form>

                <EventGrid channel={channel.key} groups={events} canUpdate={channel.canUpdate} />

                {threads !== undefined && channel.canUpdate ? (
                    <form onSubmit={submit}>
                        <Section
                            title="Forum topics"
                            description="Optional. Route enabled events to a Telegram forum topic using its message thread ID. Leave blank to post in the main chat."
                            footer={
                                <Button type="submit" size="sm" disabled={form.processing}>
                                    Save topics
                                </Button>
                            }
                        >
                            {threadEvents.length === 0 ? (
                                <p className="text-muted-foreground text-[13px]">
                                    Enable one or more events above to assign forum topic IDs.
                                </p>
                            ) : (
                                <div className="grid gap-4 lg:grid-cols-2">
                                    {threadEvents.map((event) => (
                                        <TextField
                                            key={event.key}
                                            id={`thread-${event.key}`}
                                            label={`${event.label} topic ID`}
                                            placeholder="Optional"
                                            value={form.data.threads[event.key] ?? ''}
                                            error={errors[`threads.${event.key}`]}
                                            onChange={(value) =>
                                                form.setData('threads', { ...form.data.threads, [event.key]: value })
                                            }
                                        />
                                    ))}
                                </div>
                            )}
                        </Section>
                    </form>
                ) : null}
            </div>
        </AppShell>
    );
}
