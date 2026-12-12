/** The canvas API: Coolify's API controllers at /canvas/api, called with the browser session. */

/** The team of the open canvas page, fixed when the page was opened. */
let canvasTeam = '';

export function setCanvasTeam(teamId: number): void {
    canvasTeam = String(teamId);
}

export class ApiError extends Error {
    readonly status: number;

    constructor(status: number, body: unknown) {
        const record = isRecord(body) ? body : {};
        const message = typeof record.message === 'string' ? record.message : `Request failed (HTTP ${status}).`;
        const details = isRecord(record.errors)
            ? Object.values(record.errors)
                  .flat()
                  .map(String)
                  .filter((detail) => detail !== message)
            : [];
        super([message, ...details].join(' '));
        this.status = status;
    }
}

export function isRecord(value: unknown): value is Record<string, unknown> {
    return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function xsrfToken(): string {
    const cookie = document.cookie
        .split('; ')
        .find((item) => item.startsWith('XSRF-TOKEN='))
        ?.slice('XSRF-TOKEN='.length);

    return cookie === undefined ? '' : decodeURIComponent(cookie);
}

/** One canvas API call; the parsed JSON body, or null for an empty one. */
export async function api(method: string, path: string, body?: unknown): Promise<unknown> {
    const response = await fetch(`/canvas/api${path}`, {
        method,
        credentials: 'same-origin',
        headers: {
            Accept: 'application/json',
            'X-Requested-With': 'XMLHttpRequest',
            'X-XSRF-TOKEN': xsrfToken(),
            'X-Canvas-Team': canvasTeam,
            ...(body === undefined ? {} : { 'Content-Type': 'application/json' }),
        },
        body: body === undefined ? undefined : JSON.stringify(body),
    });
    let data: unknown = null;
    try {
        data = await response.json();
    } catch {
        // An empty body.
    }
    if (!response.ok) {
        throw new ApiError(response.status, data);
    }

    return data;
}

/** The array of a list endpoint, or an empty one. */
export function asList(value: unknown): Record<string, unknown>[] {
    return Array.isArray(value) ? value.filter(isRecord) : [];
}

export function text(value: unknown): string {
    return typeof value === 'string' ? value : '';
}
