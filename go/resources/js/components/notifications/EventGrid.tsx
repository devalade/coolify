import { router } from '@inertiajs/react';
import { useState } from 'react';

import { CheckField, Section } from '@/components/settings/fields';

export interface NotificationEvent {
    key: string;
    label: string;
    helper?: string;
    enabled: boolean;
}

export interface NotificationEventGroup {
    group: string;
    events: NotificationEvent[];
}

/** The "Notification events" card: one switch per event, saved at once. */
export default function EventGrid({
    channel,
    groups,
    canUpdate,
}: {
    channel: string;
    groups: NotificationEventGroup[];
    canUpdate: boolean;
}) {
    const [overrides, setOverrides] = useState<Record<string, boolean>>({});

    const toggle = (key: string, enabled: boolean) => {
        setOverrides((current) => ({ ...current, [key]: enabled }));
        router.post(
            `/notifications/${channel}/events/${key}`,
            { enabled },
            {
                preserveScroll: true,
                onSuccess: () => setOverrides((current) => omit(current, key)),
                onError: () => setOverrides((current) => omit(current, key)),
            },
        );
    };

    return (
        <Section
            title="Notification events"
            description={
                canUpdate
                    ? 'Choose which events send a notification on this channel.'
                    : 'The events this channel sends. Only admins can change them.'
            }
        >
            <div className="grid gap-5 lg:grid-cols-2">
                {groups.map((group) => (
                    <div key={group.group} className="grid content-start gap-2">
                        <h3 className="text-muted-foreground text-[11px] font-medium tracking-wide uppercase">
                            {group.group}
                        </h3>
                        <div className="grid gap-2.5">
                            {group.events.map((event) => (
                                <div
                                    key={event.key}
                                    className={canUpdate ? undefined : 'pointer-events-none opacity-70'}
                                >
                                    <CheckField
                                        id={`event-${channel}-${event.key}`}
                                        label={event.label}
                                        helper={event.helper}
                                        checked={overrides[event.key] ?? event.enabled}
                                        onChange={(value) => toggle(event.key, value)}
                                    />
                                </div>
                            ))}
                        </div>
                    </div>
                ))}
            </div>
        </Section>
    );
}

function omit(record: Record<string, boolean>, key: string): Record<string, boolean> {
    const next = { ...record };
    delete next[key];

    return next;
}
