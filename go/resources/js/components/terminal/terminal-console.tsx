import '@xterm/xterm/css/xterm.css';

import { Send } from 'lucide-react';
import { useEffect, useRef, useState, type FormEvent } from 'react';

import { getJSON } from '@/components/shared/u11-http';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';

import {
    TerminalController,
    initialTerminalSnapshot,
    type TerminalMode,
    type TerminalSnapshot,
} from './terminal-controller';
import { formatTerminalRemainingTime, terminalCountdownTone, type TerminalClientConfig } from './terminal-protocol';

/** A one-time token and the mode it was issued for. A new nonce starts a new session. */
export interface TerminalSessionStart {
    token: string;
    mode: TerminalMode;
    nonce: number;
}

const defaultConfig: TerminalClientConfig = { protocol: '', host: '', port: '' };

/**
 * The xterm surface of the terminal pages. It connects to the terminal server
 * (docker/coolify-terminal) with the token of `session`, which the page got
 * from the application. The terminal server asks the application again before
 * it opens a shell, so nothing here grants access.
 */
export default function TerminalConsole({
    session,
    className,
}: {
    session: TerminalSessionStart | null;
    className?: string;
}) {
    const hostRef = useRef<HTMLDivElement>(null);
    const controllerRef = useRef<TerminalController | null>(null);
    const startedRef = useRef<number | null>(null);
    const [snapshot, setSnapshot] = useState<TerminalSnapshot>(initialTerminalSnapshot);
    const [ready, setReady] = useState(false);
    const [command, setCommand] = useState('');
    const [history, setHistory] = useState<string[]>([]);
    const [historyIndex, setHistoryIndex] = useState(-1);

    useEffect(() => {
        const host = hostRef.current;
        if (!host) {
            return undefined;
        }
        let cancelled = false;
        let controller: TerminalController | null = null;

        void (async () => {
            const result = await getJSON<TerminalClientConfig>('/terminal/config');
            if (cancelled) {
                return;
            }
            controller = new TerminalController({
                host,
                config: result.data ?? defaultConfig,
                onChange: setSnapshot,
            });
            await controller.load();
            if (cancelled) {
                controller.dispose();

                return;
            }
            controllerRef.current = controller;
            setReady(true);
        })();

        return () => {
            cancelled = true;
            controllerRef.current = null;
            setReady(false);
            controller?.dispose();
        };
    }, []);

    useEffect(() => {
        if (!ready || session === null || startedRef.current === session.nonce) {
            return;
        }
        startedRef.current = session.nonce;
        controllerRef.current?.begin(session.token, session.mode);
    }, [ready, session]);

    const active = snapshot.status === 'active';
    const consoleMode = snapshot.mode === 'attach' && (active || snapshot.status === 'connecting');

    const submit = (event: FormEvent) => {
        event.preventDefault();
        if (controllerRef.current?.sendConsoleLine(command)) {
            setHistory((items) => (items[items.length - 1] === command ? items : [...items.slice(-49), command]));
            setHistoryIndex(-1);
            setCommand('');
        }
    };

    const remaining = snapshot.remainingSeconds;
    const tone = remaining === null ? 'normal' : terminalCountdownTone(remaining);

    return (
        <div className={cn('bg-card flex flex-col overflow-hidden rounded-xl border shadow-sm', className)}>
            <div className="text-muted-foreground flex min-h-9 flex-wrap items-center justify-between gap-2 border-b px-3 py-1.5 text-[12px]">
                <span aria-live="polite" data-terminal-status={snapshot.status}>
                    {snapshot.status === 'idle' && (snapshot.notice ?? 'Not connected.')}
                    {snapshot.status === 'connecting' && 'Connecting…'}
                    {snapshot.status === 'active' &&
                        (snapshot.mode === 'attach' ? 'Console (read-only output)' : 'Connected')}
                    {snapshot.status === 'error' && 'Disconnected'}
                </span>
                {remaining !== null ? (
                    <span
                        data-terminal-countdown=""
                        className={cn(
                            'tabular-nums',
                            tone === 'warning' && 'text-warning',
                            tone === 'danger' && 'text-destructive',
                        )}
                    >
                        Session ends in {formatTerminalRemainingTime(remaining)}
                    </span>
                ) : null}
            </div>

            {snapshot.error ? (
                <p role="alert" className="text-destructive border-b px-3 py-2 text-[12px]">
                    {snapshot.error}
                </p>
            ) : null}
            {active && snapshot.notice ? (
                <p className="text-muted-foreground border-b px-3 py-2 text-[12px]">{snapshot.notice}</p>
            ) : null}

            <div
                ref={hostRef}
                data-terminal-surface=""
                className={cn('bg-card h-[28rem] min-h-56 w-full p-2', snapshot.status === 'idle' ? 'hidden' : '')}
            />
            {snapshot.status === 'idle' ? (
                <div
                    data-terminal-placeholder=""
                    className="text-muted-foreground flex min-h-56 items-center justify-center p-4 text-center text-[12px]"
                >
                    Pick a target to open a terminal. Sessions end after eight hours and are logged.
                </div>
            ) : null}

            {consoleMode ? (
                <form onSubmit={submit} className="flex items-center gap-2 border-t p-2">
                    <input
                        aria-label="Command"
                        value={command}
                        disabled={!active}
                        autoComplete="off"
                        spellCheck={false}
                        placeholder="Send a line to the container process"
                        onChange={(event) => setCommand(event.target.value)}
                        onKeyDown={(event) => {
                            if (event.key !== 'ArrowUp' && event.key !== 'ArrowDown') {
                                return;
                            }
                            event.preventDefault();
                            const next = Math.min(
                                history.length - 1,
                                Math.max(-1, historyIndex + (event.key === 'ArrowUp' ? 1 : -1)),
                            );
                            setHistoryIndex(next);
                            setCommand(next < 0 ? '' : (history[history.length - 1 - next] ?? ''));
                        }}
                        className="border-input bg-background focus-visible:border-ring focus-visible:ring-ring/50 h-8 min-w-0 flex-1 rounded-lg border px-3 font-mono text-[13px] outline-none focus-visible:ring-[3px] disabled:opacity-60"
                    />
                    <Button type="submit" size="sm" disabled={!active || command.trim() === ''}>
                        <Send aria-hidden="true" className="size-3.5" />
                        Send
                    </Button>
                </form>
            ) : null}
        </div>
    );
}
