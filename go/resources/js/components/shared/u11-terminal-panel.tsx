import { Link } from '@inertiajs/react';
import { TerminalSquare } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';

import { U04Select } from '@/components/application/ApplicationShell';
import { Button } from '@/components/ui/button';

import { getJSON, postJSON } from './u11-http';
import type { U11TerminalPage, U11TerminalState } from './u11-types';

interface Session {
    token: string;
    mode: 'shell' | 'attach';
    hasShell: boolean;
    attachAvailable: boolean;
}

/**
 * The terminal target picker of an application, a database or a service,
 * ported from App\Livewire\Project\Shared\ExecuteContainerCommand and
 * Terminal. It lists the running containers on the servers that allow a
 * terminal, checks the target on the server, and hands the session token to
 * the terminal client through the `coolify:terminal-session` window event.
 */
export default function U11TerminalPanel({ terminal }: { terminal: U11TerminalPage }) {
    const [state, setState] = useState<U11TerminalState | null>(null);
    const [selected, setSelected] = useState('');
    const [connecting, setConnecting] = useState(false);
    const [message, setMessage] = useState('');
    const [session, setSession] = useState<Session | null>(null);
    const autoConnected = useRef(false);

    useEffect(() => {
        const controller = new AbortController();
        void getJSON<U11TerminalState>(`${terminal.base}/terminal/containers`, controller.signal).then((result) => {
            if (!controller.signal.aborted) {
                setState(result.data);
                if (!result.data) {
                    setMessage('The containers could not be loaded.');
                }
            }
        });

        return () => controller.abort();
    }, [terminal.base]);

    const connect = async (container: string, mode?: 'shell' | 'attach') => {
        if (container === '') {
            setMessage('Please select a container.');

            return;
        }
        setConnecting(true);
        setMessage('');
        const result = await postJSON<Session & { error?: string }>(`${terminal.base}/terminal/session`, {
            container,
            mode,
        });
        setConnecting(false);
        if (!result.ok || !result.data || !result.data.token) {
            setSession(null);
            setMessage(result.data?.error ?? 'Could not start the terminal session.');

            return;
        }
        setSession(result.data);
        window.dispatchEvent(
            new CustomEvent('coolify:terminal-session', {
                detail: { container, token: result.data.token, mode: result.data.mode },
            }),
        );
    };

    useEffect(() => {
        if (state && state.containers.length === 1 && !autoConnected.current) {
            autoConnected.current = true;
            const only = state.containers[0].value;
            setSelected(only);
            void connect(only);
        }
        // connect only reads the base path of the page.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [state]);

    if (state === null) {
        return <Notice>{message || 'Loading containers…'}</Notice>;
    }

    const enabled = state.servers.filter((server) => server.terminalEnabled);
    if (state.servers.length === 0) {
        return <Notice>The server of this resource is not reachable, so a terminal cannot be opened.</Notice>;
    }
    if (enabled.length === 0) {
        return (
            <Notice>
                Terminal access is disabled on the server of this resource. An admin can turn it on in the{' '}
                <Link href={`/server/${state.servers[0].uuid}/security`} className="underline underline-offset-2">
                    server security settings
                </Link>
                .
            </Notice>
        );
    }
    if (state.containers.length === 0) {
        return <Notice>No running containers were found. Start the resource to open a terminal.</Notice>;
    }

    return (
        <section className="bg-card flex flex-col gap-3 rounded-xl border p-3 shadow-sm">
            <div className="flex flex-wrap items-end gap-3">
                <div className="w-full sm:w-80">
                    <U04Select
                        name="container"
                        label="Container"
                        defaultValue={selected || 'default'}
                        options={[{ value: 'default', label: 'Select a container' }, ...state.containers]}
                        onChange={(value) => {
                            setSelected(value === 'default' ? '' : value);
                            setSession(null);
                            if (value !== 'default') {
                                void connect(value);
                            }
                        }}
                    />
                </div>
                <Button
                    type="button"
                    disabled={connecting || selected === ''}
                    onClick={() => void connect(selected, session?.mode)}
                >
                    <TerminalSquare aria-hidden="true" className="size-3.5" />
                    {connecting ? 'Connecting…' : session ? 'Reconnect' : 'Connect'}
                </Button>
                {session?.attachAvailable ? (
                    <Button
                        type="button"
                        variant="outline"
                        disabled={connecting}
                        onClick={() => void connect(selected, session.mode === 'attach' ? 'shell' : 'attach')}
                    >
                        {session.mode === 'attach' ? 'Switch to shell' : 'Switch to console'}
                    </Button>
                ) : null}
            </div>

            {message ? (
                <p role="alert" className="text-destructive text-[12px]">
                    {message}
                </p>
            ) : null}
            {Object.values(state.errors).map((error) => (
                <p key={error} className="text-destructive text-[12px]">
                    {error}
                </p>
            ))}

            <div
                data-terminal-surface=""
                className="bg-background text-muted-foreground flex min-h-56 items-center justify-center rounded-lg border p-4 text-center text-[12px]"
            >
                {session
                    ? `Session ready in ${session.mode === 'attach' ? 'console' : 'shell'} mode. The terminal client attaches with the one-time token.`
                    : 'Pick a container to open a terminal. Sessions end after a few hours and are logged.'}
            </div>
        </section>
    );
}

function Notice({ children }: { children: React.ReactNode }) {
    return (
        <section className="bg-card rounded-xl border p-4 shadow-sm">
            <p className="text-muted-foreground text-[12px] leading-5">{children}</p>
        </section>
    );
}
