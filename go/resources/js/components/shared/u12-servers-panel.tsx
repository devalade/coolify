import { Form } from '@inertiajs/react';
import { useState } from 'react';

import { U04Field, U04Section, U04Select } from '@/components/application/ApplicationShell';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';

import type { U12ServerCard, U12ServersProps } from './u12-types';

function dotClass(type: string): string {
    switch (type) {
        case 'success':
            return 'bg-success';
        case 'warning':
            return 'bg-warning';
        case 'error':
            return 'bg-error';
        default:
            return 'bg-muted-foreground';
    }
}

function ServerRow({ card, children }: { card: U12ServerCard; children?: React.ReactNode }) {
    return (
        <li className="flex flex-wrap items-center justify-between gap-3 rounded-lg border px-3 py-2">
            <div className="min-w-0">
                <div className="flex items-center gap-2 text-[13px] font-medium">
                    <span className="truncate">{card.serverName || 'Unknown server'}</span>
                    {card.status !== '' ? (
                        <span className="text-muted-foreground inline-flex items-center gap-1.5 text-[11px] font-normal">
                            <span
                                aria-hidden="true"
                                className={cn('size-1.5 rounded-full', dotClass(card.statusType))}
                            />
                            {card.statusLabel}
                        </span>
                    ) : null}
                </div>
                <p className="text-muted-foreground text-[11px]">Network {card.network || '-'}</p>
            </div>
            {children ? <div className="flex flex-wrap items-center gap-2">{children}</div> : null}
        </li>
    );
}

/**
 * The servers screen, ported from App\Livewire\Project\Shared\Destination. An
 * application can run on more than one server; a database has one.
 */
export default function U12ServersPanel({ base, servers }: { base: string; servers: U12ServersProps }) {
    const [removing, setRemoving] = useState<string | null>(null);
    const options = servers.available.map((network) => ({
        value: network.networkUuid,
        label: `${network.serverName} (${network.network})`,
    }));

    return (
        <div className="flex flex-col gap-5">
            <U04Section title="Primary server" description="The server that runs this resource.">
                <ul className="flex flex-col gap-2">
                    <ServerRow card={servers.primary} />
                </ul>
            </U04Section>

            {servers.isApplication ? (
                <U04Section
                    title="Additional servers"
                    description="Deploy the same application to more servers. Removing a server only detaches it. Stop its containers yourself."
                >
                    {servers.additional.length === 0 ? (
                        <p className="text-muted-foreground text-[12px]">No additional servers.</p>
                    ) : (
                        <ul className="flex flex-col gap-2">
                            {servers.additional.map((card) => {
                                const key = `${card.serverId}:${card.networkId}`;

                                return (
                                    <ServerRow key={key} card={card}>
                                        {servers.canUpdate ? (
                                            <>
                                                <Form action={`${base}/servers/promote`} method="post">
                                                    {({ processing }) => (
                                                        <>
                                                            <input
                                                                type="hidden"
                                                                name="network_id"
                                                                value={card.networkId}
                                                            />
                                                            <input
                                                                type="hidden"
                                                                name="server_id"
                                                                value={card.serverId}
                                                            />
                                                            <Button
                                                                type="submit"
                                                                size="sm"
                                                                variant="outline"
                                                                disabled={processing}
                                                            >
                                                                Make primary
                                                            </Button>
                                                        </>
                                                    )}
                                                </Form>
                                                <Button
                                                    type="button"
                                                    size="sm"
                                                    variant="outline"
                                                    onClick={() => setRemoving(removing === key ? null : key)}
                                                >
                                                    Remove
                                                </Button>
                                            </>
                                        ) : null}
                                        {removing === key ? (
                                            <Form
                                                action={`${base}/servers/remove`}
                                                method="post"
                                                className="flex w-full flex-wrap items-end gap-2 pt-2"
                                            >
                                                {({ processing, errors }) => (
                                                    <>
                                                        <input type="hidden" name="network_id" value={card.networkId} />
                                                        <input type="hidden" name="server_id" value={card.serverId} />
                                                        <div className="min-w-[200px] flex-1">
                                                            <U04Field
                                                                name="password"
                                                                label="Your password"
                                                                type="password"
                                                                error={errors.password}
                                                            />
                                                        </div>
                                                        <Button
                                                            type="submit"
                                                            variant="destructive"
                                                            disabled={processing}
                                                        >
                                                            Remove server
                                                        </Button>
                                                    </>
                                                )}
                                            </Form>
                                        ) : null}
                                    </ServerRow>
                                );
                            })}
                        </ul>
                    )}

                    {servers.canUpdate ? (
                        <div className="mt-4 border-t pt-4">
                            {servers.unavailableReason !== '' ? (
                                <p className="text-muted-foreground text-[12px] leading-5">
                                    {servers.unavailableReason}
                                </p>
                            ) : options.length === 0 ? (
                                <p className="text-muted-foreground text-[12px]">
                                    No other server can take this application.
                                </p>
                            ) : (
                                <Form
                                    action={`${base}/servers`}
                                    method="post"
                                    className="flex flex-wrap items-end gap-3"
                                >
                                    {({ processing, errors }) => (
                                        <>
                                            <div className="min-w-[260px] flex-1">
                                                <U04Select
                                                    name="destination_uuid"
                                                    label="Add a server"
                                                    defaultValue={options[0].value}
                                                    options={options}
                                                    error={errors.destination_uuid}
                                                />
                                            </div>
                                            <Button type="submit" disabled={processing}>
                                                Add server
                                            </Button>
                                        </>
                                    )}
                                </Form>
                            )}
                        </div>
                    ) : null}
                </U04Section>
            ) : null}
        </div>
    );
}
