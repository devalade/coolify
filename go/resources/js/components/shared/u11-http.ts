/** GET a JSON endpoint of a runtime screen; null when the request fails. */
export async function getJSON<T>(
    url: string,
    signal?: AbortSignal,
    headers: Record<string, string> = {},
): Promise<{ ok: boolean; status: number; data: T | null }> {
    try {
        const response = await fetch(url, { headers: { Accept: 'application/json', ...headers }, signal });
        const data = response.headers.get('content-type')?.includes('json') ? ((await response.json()) as T) : null;

        return { ok: response.ok, status: response.status, data };
    } catch {
        return { ok: false, status: 0, data: null };
    }
}

/** POST JSON with the CSRF cookie of the session. */
export async function postJSON<T>(
    url: string,
    body: unknown,
    headers: Record<string, string> = {},
): Promise<{ ok: boolean; status: number; data: T | null }> {
    const cookie = document.cookie
        .split('; ')
        .find((item) => item.startsWith('XSRF-TOKEN='))
        ?.slice('XSRF-TOKEN='.length);
    try {
        const response = await fetch(url, {
            method: 'POST',
            headers: {
                'Content-Type': 'application/json',
                Accept: 'application/json',
                'X-XSRF-TOKEN': cookie ? decodeURIComponent(cookie) : '',
                ...headers,
            },
            body: JSON.stringify(body),
        });
        const data = response.headers.get('content-type')?.includes('json') ? ((await response.json()) as T) : null;

        return { ok: response.ok, status: response.status, data };
    } catch {
        return { ok: false, status: 0, data: null };
    }
}
