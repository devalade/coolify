import { TerminalSquare } from 'lucide-react';
import { useEffect, useRef } from 'react';

import type { Shell } from '@/components/app-shell/types';
import ServerShell, { SettingsSection } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import TerminalConsole from '@/components/terminal/terminal-console';
import { useTerminalSession } from '@/components/terminal/use-terminal-session';
import { Button } from '@/components/ui/button';

interface Props {
    shell: Shell;
    server: ServerSummary;
    enabled: boolean;
    functional: boolean;
}

/** The shell of the server itself, ported from ExecuteContainerCommand of type server. */
export default function ServerTerminal({ shell, server, enabled, functional }: Props) {
    const terminal = useTerminalSession();
    const { start } = terminal;
    const started = useRef(false);
    const available = enabled && functional;

    useEffect(() => {
        if (available && !started.current) {
            started.current = true;
            void start({ server: server.uuid });
        }
    }, [available, server.uuid, start]);

    return (
        <ServerShell shell={shell} server={server} active="terminal">
            <SettingsSection
                title="Terminal"
                description="Open a shell on this server. Every session is logged and ends after eight hours."
                actions={
                    available ? (
                        <Button
                            type="button"
                            size="sm"
                            variant="outline"
                            disabled={terminal.busy}
                            onClick={() => void terminal.start({ server: server.uuid })}
                        >
                            <TerminalSquare aria-hidden="true" className="size-3.5" />
                            {terminal.busy ? 'Connecting…' : 'Reconnect'}
                        </Button>
                    ) : undefined
                }
            >
                {!enabled ? (
                    <p className="text-muted-foreground text-[12px] leading-5">
                        Terminal access is disabled on this server. Turn it on in the security settings.
                    </p>
                ) : !functional ? (
                    <p className="text-muted-foreground text-[12px] leading-5">
                        The server is not functional, so a terminal cannot be opened. Validate the server first.
                    </p>
                ) : (
                    <>
                        {terminal.message ? (
                            <p role="alert" className="text-destructive mb-2 text-[12px]">
                                {terminal.message}
                            </p>
                        ) : null}
                        <TerminalConsole session={terminal.session} />
                    </>
                )}
            </SettingsSection>
        </ServerShell>
    );
}
