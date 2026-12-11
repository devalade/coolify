/**
 * The wire protocol of the terminal server (docker/coolify-terminal), ported
 * from resources/js/terminal-connection.js and terminal-session-timer.js of the
 * PHP application. The server did not change, so these values must not either.
 */

/** Close codes of the terminal server. Browsers cannot read the status of a rejected handshake. */
export const TERMINAL_CLOSE_CODES = {
    normal: 1000,
    /** The cookie of the browser session was rejected. */
    authRejected: 4401,
    /** The one-time token was rejected. */
    tokenRejected: 4403,
} as const;

export const TERMINAL_CONNECT_TIMEOUT_MS = 15_000;
export const TERMINAL_SESSION_START_TIMEOUT_MS = 20_000;
export const TERMINAL_KEEPALIVE_MS = 30_000;

/** The terminal server ends every PTY after this long. */
export const MAX_TERMINAL_SESSION_SECONDS = 8 * 60 * 60;
export const TERMINAL_SESSION_WARNING_SECONDS = 30 * 60;
export const TERMINAL_SESSION_DANGER_SECONDS = 5 * 60;

/** Pending xterm writes before the server is asked to pause its output. */
export const TERMINAL_MAX_PENDING_WRITES = 5;

export const TERMINAL_ERRORS = {
    authRejected: 'Terminal access was rejected. Reload the page and try again.',
    connectionFailed: 'Could not connect to the terminal server. Reload the page and try again.',
    timeout: 'Timed out while connecting to the terminal. Reload the page and try again.',
    unprocessable: 'Something went wrong while starting the session. Please try again.',
    connectionLost: 'The connection to the terminal server was lost.',
} as const;

export interface TerminalClientConfig {
    protocol: string;
    host: string;
    port: string;
}

/** Where the terminal server listens, from window.terminalConfig of the PHP page. */
export function terminalSocketURL(
    config: TerminalClientConfig,
    page: { protocol: string; hostname: string; port: string },
): string {
    let protocol = page.protocol === 'https:' ? 'wss' : 'ws';
    let port = page.port === '' ? '' : ':6002';
    let host = page.hostname;

    if (config.host !== '') {
        host = config.host;
    }
    if (config.port !== '') {
        port = `:${config.port}`;
    }
    if (config.protocol !== '') {
        protocol = config.protocol;
    }

    return `${protocol}://${host}${port}/terminal/ws`;
}

export function isTerminalAuthRejectionCode(code: number): boolean {
    return code === TERMINAL_CLOSE_CODES.authRejected || code === TERMINAL_CLOSE_CODES.tokenRejected;
}

export type TerminalControl = 'pty-ready' | 'pty-exited' | 'unprocessable' | 'pong' | 'ended' | 'rejected' | 'unknown';

/**
 * Reads a text frame of the terminal server. PTY output arrives in binary
 * frames, so output of the remote shell can never look like one of these.
 */
export function classifyTerminalControl(data: string): TerminalControl {
    if (data === 'pty-ready' || data === 'pty-exited' || data === 'unprocessable' || data === 'pong') {
        return data;
    }
    if (data.startsWith('Terminal session ended:')) {
        return 'ended';
    }
    if (data.startsWith('Unauthorized:') || data.startsWith('Invalid SSH command:')) {
        return 'rejected';
    }

    return 'unknown';
}

export type TerminalCloseOutcome =
    | { kind: 'normal' }
    | { kind: 'auth-rejected'; error: string }
    | { kind: 'lost'; error: string };

/** Decides how a close of the socket is reported. A new socket needs a new token, so nothing reconnects. */
export function terminalCloseOutcome(code: number): TerminalCloseOutcome {
    if (isTerminalAuthRejectionCode(code)) {
        return { kind: 'auth-rejected', error: TERMINAL_ERRORS.authRejected };
    }
    if (code === TERMINAL_CLOSE_CODES.normal) {
        return { kind: 'normal' };
    }

    return { kind: 'lost', error: TERMINAL_ERRORS.connectionLost };
}

export function formatTerminalRemainingTime(seconds: number): string {
    const remaining = Math.max(0, Math.ceil(seconds));
    if (remaining === 0) {
        return 'expired';
    }

    const totalMinutes = Math.floor(remaining / 60);
    const hours = Math.floor(totalMinutes / 60);
    const minutes = totalMinutes % 60;
    const rest = String(remaining % 60).padStart(2, '0');

    return hours === 0 ? `${minutes}m ${rest}s` : `${hours}h ${String(minutes).padStart(2, '0')}m ${rest}s`;
}

export type TerminalCountdownTone = 'normal' | 'warning' | 'danger';

export function terminalCountdownTone(seconds: number): TerminalCountdownTone {
    if (seconds <= TERMINAL_SESSION_DANGER_SECONDS) {
        return 'danger';
    }

    return seconds <= TERMINAL_SESSION_WARNING_SECONDS ? 'warning' : 'normal';
}

/**
 * A line for the command box of the console mode. The line goes to the stdin of
 * the container process, so empty lines and control characters are refused.
 */
export function terminalConsoleLine(command: string): string | null {
    if (command.trim() === '') {
        return null;
    }
    for (const character of command) {
        const code = character.charCodeAt(0);
        if (code < 0x20 || code === 0x7f) {
            return null;
        }
    }

    return `${command}\n`;
}
