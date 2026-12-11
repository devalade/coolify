import { useCallback, useRef, useState } from 'react';

import { postJSON } from '@/components/shared/u11-http';

import type { TerminalMode } from './terminal-controller';
import type { TerminalSessionStart } from './terminal-console';

interface TokenAnswer {
    token?: string;
    mode?: TerminalMode;
    hasShell?: boolean;
    attachAvailable?: boolean;
    error?: string;
}

export interface TerminalTarget {
    /** The uuid of the server. */
    server: string;
    /** The container name; empty for the shell of the server itself. */
    container?: string;
    mode?: TerminalMode;
}

/**
 * Asks the application for a one-time token (POST /terminal/token). The
 * application checks the user, the team, the server and the container before
 * it answers, so a refusal comes back as a message to show.
 */
export function useTerminalSession() {
    const [session, setSession] = useState<TerminalSessionStart | null>(null);
    const [busy, setBusy] = useState(false);
    const [message, setMessage] = useState('');
    const [attachAvailable, setAttachAvailable] = useState(false);
    const nonce = useRef(0);

    const start = useCallback(async (target: TerminalTarget) => {
        setBusy(true);
        setMessage('');
        const result = await postJSON<TokenAnswer>('/terminal/token', {
            server: target.server,
            container: target.container ?? '',
            mode: target.mode ?? '',
        });
        setBusy(false);
        const data = result.data;
        if (!result.ok || !data?.token) {
            setSession(null);
            setMessage(data?.error ?? 'Could not start the terminal session.');

            return false;
        }
        nonce.current += 1;
        setAttachAvailable(data.attachAvailable === true);
        setSession({ token: data.token, mode: data.mode === 'attach' ? 'attach' : 'shell', nonce: nonce.current });

        return true;
    }, []);

    return { session, busy, message, attachAvailable, start, setMessage };
}
