import type { FitAddon } from '@xterm/addon-fit';
import type { Terminal } from '@xterm/xterm';

import {
    MAX_TERMINAL_SESSION_SECONDS,
    TERMINAL_CONNECT_TIMEOUT_MS,
    TERMINAL_ERRORS,
    TERMINAL_KEEPALIVE_MS,
    TERMINAL_MAX_PENDING_WRITES,
    TERMINAL_SESSION_START_TIMEOUT_MS,
    classifyTerminalControl,
    terminalCloseOutcome,
    terminalConsoleLine,
    terminalSocketURL,
    type TerminalClientConfig,
} from './terminal-protocol';

export type TerminalMode = 'shell' | 'attach';
export type TerminalStatus = 'idle' | 'connecting' | 'active' | 'error';

/** What the page shows. The controller owns everything else. */
export interface TerminalSnapshot {
    status: TerminalStatus;
    mode: TerminalMode;
    error: string | null;
    /** A notice of the terminal server, such as why it ended the session. */
    notice: string | null;
    /** Seconds before the server ends the session, while it is active. */
    remainingSeconds: number | null;
    /** The server refused the cookie or the token; only a reload helps. */
    authRejected: boolean;
}

export const initialTerminalSnapshot: TerminalSnapshot = {
    status: 'idle',
    mode: 'shell',
    error: null,
    notice: null,
    remainingSeconds: null,
    authRejected: false,
};

// The sixteen ANSI colors are terminal semantics, not interface chrome, so they stay fixed.
const ANSI_COLORS = {
    black: '#675f70',
    red: '#ef7272',
    green: '#7bd88f',
    yellow: '#e7bd68',
    blue: '#85aacb',
    magenta: '#c792ea',
    cyan: '#72d5d0',
    white: '#d8d2df',
    brightBlack: '#8a8292',
    brightRed: '#ff9b9b',
    brightGreen: '#a5e7b2',
    brightYellow: '#f2d596',
    brightBlue: '#b0c8df',
    brightMagenta: '#ddb3f4',
    brightCyan: '#a7e8e4',
    brightWhite: '#ffffff',
};

/** A CSS value of the theme as a hex color, which xterm always accepts. */
function resolveColor(value: string, fallback: string): string {
    const canvas = document.createElement('canvas');
    canvas.width = 1;
    canvas.height = 1;
    const context = canvas.getContext('2d');
    if (!context) {
        return fallback;
    }
    context.fillStyle = fallback;
    context.fillStyle = value;
    context.clearRect(0, 0, 1, 1);
    context.fillRect(0, 0, 1, 1);
    const [red, green, blue, alpha] = context.getImageData(0, 0, 1, 1).data;
    const hex = (channel: number) => channel.toString(16).padStart(2, '0');

    return `#${hex(red)}${hex(green)}${hex(blue)}${alpha === 255 ? '' : hex(alpha)}`;
}

function themeColor(name: string, fallback: string): string {
    const probe = document.createElement('span');
    probe.style.color = `var(${name})`;
    probe.style.display = 'none';
    document.body.appendChild(probe);
    const value = getComputedStyle(probe).color;
    probe.remove();

    return resolveColor(value, fallback);
}

function terminalTheme() {
    return {
        ...ANSI_COLORS,
        background: themeColor('--card', '#121212'),
        foreground: themeColor('--card-foreground', '#eeeeee'),
        cursor: themeColor('--primary', '#6b16ed'),
        cursorAccent: themeColor('--card', '#121212'),
        selectionBackground: themeColor('--accent', '#444444'),
    };
}

interface ControllerOptions {
    host: HTMLElement;
    config: TerminalClientConfig;
    onChange: (snapshot: TerminalSnapshot) => void;
}

/**
 * The xterm client of one terminal. It speaks the protocol of the terminal
 * server, as resources/js/terminal.js of the PHP application did: a one-time
 * token starts a PTY, binary frames carry its output, and JSON frames carry
 * input, resizes and flow control. The page owns no socket state.
 *
 * A token is single-use, so the controller never replays one: a lost socket
 * ends the session, and the page asks for a new token to start another.
 */
export class TerminalController {
    private readonly host: HTMLElement;
    private readonly config: TerminalClientConfig;
    private readonly onChange: (snapshot: TerminalSnapshot) => void;

    private snapshot: TerminalSnapshot = initialTerminalSnapshot;
    private term: Terminal | null = null;
    private fit: FitAddon | null = null;
    private opened = false;
    private socket: WebSocket | null = null;
    private pendingToken: string | null = null;
    private pendingWrites = 0;
    private paused = false;
    private ptySize: { cols: number; rows: number } | null = null;
    private startedAt = 0;
    private disposed = false;

    private connectTimer: number | null = null;
    private startTimer: number | null = null;
    private keepAliveTimer: number | null = null;
    private countdownTimer: number | null = null;
    private resizeTimer: number | null = null;
    private resizeObserver: ResizeObserver | null = null;
    private themeObserver: MutationObserver | null = null;

    constructor(options: ControllerOptions) {
        this.host = options.host;
        this.config = options.config;
        this.onChange = options.onChange;
    }

    /** Loads xterm, which touches the window, so it must not load on the server. */
    async load(): Promise<void> {
        const [{ Terminal }, { FitAddon }] = await Promise.all([import('@xterm/xterm'), import('@xterm/addon-fit')]);
        if (this.disposed) {
            return;
        }

        const term = new Terminal({
            cols: 80,
            rows: 30,
            fontFamily: '"Geist Mono", "SFMono-Regular", Menlo, Monaco, Consolas, "Liberation Mono", monospace',
            fontSize: 13,
            fontWeight: '500',
            fontWeightBold: '700',
            lineHeight: 1.15,
            cursorBlink: true,
            cursorStyle: 'block',
            scrollback: 5000,
            theme: terminalTheme(),
        });
        const fit = new FitAddon();
        term.loadAddon(fit);
        term.onData((data) => {
            // Console mode is read-only: commands go through the command box.
            if (this.snapshot.mode !== 'attach') {
                this.send({ message: data });
            }
        });
        this.term = term;
        this.fit = fit;

        this.resizeObserver = new ResizeObserver(() => {
            if (this.resizeTimer !== null) {
                window.clearTimeout(this.resizeTimer);
            }
            this.resizeTimer = window.setTimeout(() => this.resize(), 50);
        });
        this.resizeObserver.observe(this.host);
        this.themeObserver = new MutationObserver(() => {
            if (this.term) {
                this.term.options.theme = terminalTheme();
            }
        });
        this.themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['class', 'style'] });
    }

    /** Starts a session with a token that was issued a moment ago. */
    begin(token: string, mode: TerminalMode): void {
        if (!this.term || this.disposed) {
            return;
        }
        this.term.options.disableStdin = mode === 'attach';
        this.term.options.cursorBlink = mode !== 'attach';
        this.term.options.cursorInactiveStyle = mode === 'attach' ? 'none' : 'outline';

        this.pendingToken = token;
        this.update({ status: 'connecting', mode, error: null, notice: null, authRejected: false });
        this.armStartTimeout();
        this.ensureSocket();
    }

    /** Sends one line of the command box to the process in console mode. */
    sendConsoleLine(command: string): boolean {
        const line = terminalConsoleLine(command);
        if (line === null || this.snapshot.status !== 'active' || this.snapshot.mode !== 'attach') {
            return false;
        }
        this.send({ message: line });
        this.term?.scrollToBottom();

        return true;
    }

    focus(): void {
        this.term?.focus();
    }

    dispose(): void {
        this.disposed = true;
        this.clearTimers();
        this.resizeObserver?.disconnect();
        this.themeObserver?.disconnect();
        if (this.socket) {
            this.socket.onclose = null;
            this.socket.close(1000);
            this.socket = null;
        }
        this.term?.dispose();
        this.term = null;
    }

    private update(change: Partial<TerminalSnapshot>): void {
        this.snapshot = { ...this.snapshot, ...change };
        this.onChange(this.snapshot);
    }

    private send(message: Record<string, unknown>): void {
        if (this.socket?.readyState === WebSocket.OPEN) {
            this.socket.send(JSON.stringify(message));
        }
    }

    private ensureSocket(): void {
        if (this.socket?.readyState === WebSocket.OPEN) {
            this.flushToken();

            return;
        }
        if (this.socket?.readyState === WebSocket.CONNECTING) {
            return;
        }

        const url = terminalSocketURL(this.config, {
            protocol: window.location.protocol,
            hostname: window.location.hostname,
            port: window.location.port,
        });
        const socket = new WebSocket(url);
        // PTY output arrives in binary frames; text frames are control messages.
        socket.binaryType = 'arraybuffer';
        socket.onopen = () => {
            this.clearTimer('connectTimer');
            this.flushToken();
            if (this.keepAliveTimer === null) {
                this.keepAliveTimer = window.setInterval(() => this.send({ ping: true }), TERMINAL_KEEPALIVE_MS);
            }
        };
        socket.onmessage = (event: MessageEvent<string | ArrayBuffer>) => this.receive(event.data);
        socket.onerror = () => {
            if (this.snapshot.status === 'connecting') {
                this.fail(TERMINAL_ERRORS.connectionFailed);
            }
        };
        socket.onclose = (event) => this.closed(event.code);
        this.socket = socket;

        this.connectTimer = window.setTimeout(() => {
            if (this.socket?.readyState === WebSocket.CONNECTING) {
                this.fail(TERMINAL_ERRORS.timeout);
                this.socket.close();
            }
        }, TERMINAL_CONNECT_TIMEOUT_MS);
    }

    private flushToken(): void {
        if (this.pendingToken === null) {
            return;
        }
        this.send({ terminalToken: this.pendingToken });
        this.pendingToken = null;
    }

    private armStartTimeout(): void {
        this.clearTimer('startTimer');
        this.startTimer = window.setTimeout(() => {
            this.startTimer = null;
            if (this.snapshot.status === 'connecting') {
                // A single-use token must not be sent after the user was told to retry.
                this.pendingToken = null;
                this.fail(TERMINAL_ERRORS.timeout);
            }
        }, TERMINAL_SESSION_START_TIMEOUT_MS);
    }

    private receive(data: string | ArrayBuffer): void {
        if (typeof data !== 'string') {
            this.write(new Uint8Array(data));

            return;
        }

        switch (classifyTerminalControl(data)) {
            case 'pty-ready':
                this.onPtyReady();
                break;
            case 'pty-exited':
                this.stopSession();
                this.term?.reset();
                this.update({ status: 'idle', remainingSeconds: null, notice: 'The session has ended.' });
                break;
            case 'unprocessable':
                this.stopSession();
                this.term?.reset();
                this.fail(TERMINAL_ERRORS.unprocessable);
                break;
            case 'ended':
                this.update({ notice: data });
                break;
            case 'rejected':
                this.pendingToken = null;
                this.stopSession();
                this.fail(data);
                break;
            case 'pong':
            case 'unknown':
                break;
        }
    }

    private onPtyReady(): void {
        const term = this.term;
        if (!term) {
            return;
        }
        this.clearTimer('startTimer');
        if (this.opened) {
            // A new session in the same terminal keeps the scrollback.
            term.write(`\r\n\x1b[32m── Session started at ${new Date().toLocaleTimeString()} ──\x1b[0m\r\n`);
        } else {
            term.open(this.host);
            this.opened = true;
        }
        this.ptySize = null;
        this.startedAt = Date.now();
        this.update({ status: 'active', error: null, notice: null, remainingSeconds: MAX_TERMINAL_SESSION_SECONDS });
        this.startCountdown();
        this.resize();
        window.setTimeout(() => this.resize(), 200);
        term.focus();
    }

    private write(data: Uint8Array): void {
        const term = this.term;
        if (!term) {
            return;
        }
        this.pendingWrites++;
        term.write(data, () => {
            this.pendingWrites = Math.max(0, this.pendingWrites - 1);
            if (this.pendingWrites > TERMINAL_MAX_PENDING_WRITES && !this.paused) {
                this.paused = true;
                this.send({ pause: true });
            } else if (this.pendingWrites <= Math.floor(TERMINAL_MAX_PENDING_WRITES / 2) && this.paused) {
                this.paused = false;
                this.send({ resume: true });
            }
        });
    }

    private resize(): void {
        const term = this.term;
        if (!term || !this.fit || !this.opened || this.snapshot.status !== 'active') {
            return;
        }
        // A host that is not laid out yet makes the fit addon read a wrong size.
        if (this.host.clientHeight < 24 || this.host.clientWidth < 24) {
            window.setTimeout(() => this.resize(), 50);

            return;
        }
        this.fit.fit();
        const { cols, rows } = term;
        if (cols > 0 && rows > 0 && (cols !== this.ptySize?.cols || rows !== this.ptySize.rows)) {
            this.send({ resize: { cols, rows } });
            this.ptySize = { cols, rows };
        }
    }

    private startCountdown(): void {
        this.clearTimer('countdownTimer');
        this.countdownTimer = window.setInterval(() => {
            const elapsed = (Date.now() - this.startedAt) / 1000;
            this.update({ remainingSeconds: Math.max(0, MAX_TERMINAL_SESSION_SECONDS - elapsed) });
        }, 1000);
    }

    private stopSession(): void {
        this.clearTimer('startTimer');
        this.clearTimer('countdownTimer');
        this.paused = false;
        this.pendingWrites = 0;
    }

    private closed(code: number): void {
        this.socket = null;
        this.clearTimers();
        this.pendingToken = null;
        const outcome = terminalCloseOutcome(code);
        if (outcome.kind === 'normal') {
            return;
        }
        if (this.snapshot.status === 'active' && this.opened) {
            const stamp = new Date().toLocaleTimeString();
            this.term?.write(`\r\n\x1b[33m── Connection lost at ${stamp} ──\x1b[0m\r\n`);
        }
        // A socket that never opened did not lose a connection: say it could not connect.
        const error =
            !this.opened && outcome.error === TERMINAL_ERRORS.connectionLost
                ? TERMINAL_ERRORS.connectionFailed
                : outcome.error;
        this.update({
            status: 'error',
            error,
            remainingSeconds: null,
            authRejected: outcome.kind === 'auth-rejected',
        });
    }

    private fail(message: string): void {
        this.clearTimer('startTimer');
        this.update({ status: 'error', error: message, remainingSeconds: null });
    }

    private clearTimer(
        name: 'connectTimer' | 'startTimer' | 'keepAliveTimer' | 'countdownTimer' | 'resizeTimer',
    ): void {
        const timer = this[name];
        if (timer === null) {
            return;
        }
        if (name === 'keepAliveTimer' || name === 'countdownTimer') {
            window.clearInterval(timer);
        } else {
            window.clearTimeout(timer);
        }
        this[name] = null;
    }

    private clearTimers(): void {
        for (const name of ['connectTimer', 'startTimer', 'keepAliveTimer', 'countdownTimer', 'resizeTimer'] as const) {
            this.clearTimer(name);
        }
    }
}
