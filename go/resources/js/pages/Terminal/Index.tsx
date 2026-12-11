import { TerminalSquare } from 'lucide-react';
import { useEffect, useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { getJSON } from '@/components/shared/u11-http';
import TerminalConsole from '@/components/terminal/terminal-console';
import { useTerminalSession } from '@/components/terminal/use-terminal-session';
import { Button } from '@/components/ui/button';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

interface ServerOption {
    uuid: string;
    name: string;
}

interface ContainerOption {
    value: string;
    name: string;
    label: string;
    server: string;
    serverUuid: string;
}

interface Targets {
    servers: ServerOption[];
    containers: ContainerOption[];
    errors: Record<string, string>;
}

interface Props {
    shell: Shell;
    servers: ServerOption[];
}

const hostPrefix = 'host:';

/** The terminal of the team, ported from App\Livewire\Terminal\Index: a shell on a server or in a container. */
export default function TerminalIndex({ shell, servers }: Props) {
    const [targets, setTargets] = useState<Targets | null>(null);
    const [loadFailed, setLoadFailed] = useState(false);
    const [selected, setSelected] = useState('');
    const terminal = useTerminalSession();

    useEffect(() => {
        const controller = new AbortController();
        void getJSON<Targets>('/terminal/targets', controller.signal).then((result) => {
            if (controller.signal.aborted) {
                return;
            }
            setTargets(result.data);
            setLoadFailed(result.data === null);
        });

        return () => controller.abort();
    }, []);

    const containers = targets?.containers ?? [];
    const options = [
        ...servers.map((server) => ({ value: `${hostPrefix}${server.uuid}`, label: `${server.name} (server)` })),
        ...containers.map((container) => ({ value: container.value, label: container.label })),
    ];

    const connect = async (value: string, mode?: 'shell' | 'attach') => {
        if (value === '') {
            terminal.setMessage('Please select a server or container.');

            return;
        }
        if (value.startsWith(hostPrefix)) {
            await terminal.start({ server: value.slice(hostPrefix.length) });

            return;
        }
        const [server, ...rest] = value.split(':');
        await terminal.start({ server, container: rest.join(':'), mode });
    };

    return (
        <AppShell shell={shell} title="Terminal">
            <div className="flex flex-col gap-4">
                <div>
                    <h1 className="text-xl font-semibold">Terminal</h1>
                    <p className="text-muted-foreground text-[13px]">
                        Open a shell on a server or in a running container. Every session is logged and ends after eight
                        hours.
                    </p>
                </div>

                {servers.length === 0 ? (
                    <section className="bg-card rounded-xl border p-4 shadow-sm">
                        <p className="text-muted-foreground text-[12px] leading-5">
                            No reachable server allows a terminal. Turn terminal access on in the security settings of a
                            server to use it here.
                        </p>
                    </section>
                ) : (
                    <section className="flex flex-col gap-3">
                        <div className="flex flex-wrap items-end gap-3">
                            <div className="flex w-full flex-col gap-1.5 sm:w-96">
                                <span className="text-[12px] font-medium">Target</span>
                                <Select
                                    value={selected === '' ? null : selected}
                                    onValueChange={(value) => {
                                        const next = value ?? '';
                                        setSelected(next);
                                        void connect(next);
                                    }}
                                >
                                    <SelectTrigger aria-label="Target" className="h-8 w-full">
                                        <SelectValue placeholder="Select a server or container" />
                                    </SelectTrigger>
                                    <SelectContent>
                                        {options.map((option) => (
                                            <SelectItem key={option.value} value={option.value}>
                                                {option.label}
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                            </div>
                            <Button
                                type="button"
                                disabled={terminal.busy || selected === ''}
                                onClick={() => void connect(selected, terminal.session?.mode)}
                            >
                                <TerminalSquare aria-hidden="true" className="size-3.5" />
                                {terminal.busy ? 'Connecting…' : terminal.session ? 'Reconnect' : 'Connect'}
                            </Button>
                            {terminal.attachAvailable && !selected.startsWith(hostPrefix) ? (
                                <Button
                                    type="button"
                                    variant="outline"
                                    disabled={terminal.busy}
                                    onClick={() =>
                                        void connect(selected, terminal.session?.mode === 'attach' ? 'shell' : 'attach')
                                    }
                                >
                                    {terminal.session?.mode === 'attach' ? 'Switch to shell' : 'Switch to console'}
                                </Button>
                            ) : null}
                        </div>

                        {targets === null && !loadFailed ? (
                            <p className="text-muted-foreground text-[12px]">Loading containers…</p>
                        ) : null}
                        {loadFailed ? (
                            <p role="alert" className="text-destructive text-[12px]">
                                The containers could not be loaded.
                            </p>
                        ) : null}
                        {targets && containers.length === 0 && Object.keys(targets.errors).length === 0 ? (
                            <p className="text-muted-foreground text-[12px]">No running containers were found.</p>
                        ) : null}
                        {Object.entries(targets?.errors ?? {}).map(([uuid, error]) => (
                            <p key={uuid} role="alert" className="text-destructive text-[12px]">
                                {error}
                            </p>
                        ))}
                        {terminal.message ? (
                            <p role="alert" className="text-destructive text-[12px]">
                                {terminal.message}
                            </p>
                        ) : null}
                    </section>
                )}

                <TerminalConsole session={terminal.session} />
            </div>
        </AppShell>
    );
}
