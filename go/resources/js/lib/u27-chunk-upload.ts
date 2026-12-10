/** The chunk size of the PHP restore form (Dropzone chunkSize: 10000000). */
export const U27_CHUNK_BYTES = 10_000_000;

/** The largest backup the server takes (10 GiB). */
export const U27_MAX_BYTES = 10 * 1024 * 1024 * 1024;

const RETRIES = 2;

export type U27UploadResult = { ok: true; mimeType: string } | { ok: false; message: string };

function xsrfToken(): string {
    const cookie = document.cookie
        .split('; ')
        .find((item) => item.startsWith('XSRF-TOKEN='))
        ?.slice('XSRF-TOKEN='.length);

    return cookie ? decodeURIComponent(cookie) : '';
}

function uploadId(): string {
    if (typeof crypto.randomUUID === 'function') {
        return crypto.randomUUID();
    }

    return Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) => byte.toString(16).padStart(2, '0')).join(
        '',
    );
}

interface ChunkAnswer {
    ok: boolean;
    status: number;
    body: { error?: string; message?: string; mime_type?: string } | null;
}

async function sendChunk(url: string, form: FormData, signal?: AbortSignal): Promise<ChunkAnswer> {
    const response = await fetch(url, {
        method: 'POST',
        headers: { Accept: 'application/json', 'X-XSRF-TOKEN': xsrfToken() },
        body: form,
        credentials: 'same-origin',
        signal,
    });
    const body = response.headers.get('content-type')?.includes('json')
        ? ((await response.json()) as ChunkAnswer['body'])
        : null;

    return { ok: response.ok, status: response.status, body };
}

/**
 * Sends a file to the chunked upload route, one chunk at a time, with the field
 * names of Dropzone. A chunk that fails on the network is sent again; a refusal
 * of the server ends the upload.
 */
export async function uploadInChunks(
    url: string,
    file: File,
    onProgress: (percent: number) => void,
    signal?: AbortSignal,
): Promise<U27UploadResult> {
    if (file.size === 0) {
        return { ok: false, message: 'The file is empty.' };
    }
    if (file.size > U27_MAX_BYTES) {
        return { ok: false, message: 'File exceeds maximum allowed size of 10 GiB.' };
    }

    const id = uploadId();
    const total = Math.max(1, Math.ceil(file.size / U27_CHUNK_BYTES));
    for (let index = 0; index < total; index++) {
        const offset = index * U27_CHUNK_BYTES;
        const form = new FormData();
        form.append('dzuuid', id);
        form.append('dzchunkindex', String(index));
        form.append('dztotalfilesize', String(file.size));
        form.append('dzchunksize', String(U27_CHUNK_BYTES));
        form.append('dztotalchunkcount', String(total));
        form.append('dzchunkbyteoffset', String(offset));
        form.append('file', file.slice(offset, offset + U27_CHUNK_BYTES), file.name);

        let answer: ChunkAnswer | null = null;
        for (let attempt = 0; attempt <= RETRIES && answer === null; attempt++) {
            try {
                answer = await sendChunk(url, form, signal);
            } catch (error) {
                if (signal?.aborted || attempt === RETRIES) {
                    return {
                        ok: false,
                        message: signal?.aborted ? 'The upload was canceled.' : 'The upload lost its connection.',
                    };
                }
                if (error instanceof DOMException && error.name === 'AbortError') {
                    return { ok: false, message: 'The upload was canceled.' };
                }
            }
        }
        if (answer === null || !answer.ok) {
            return {
                ok: false,
                message: answer?.body?.error ?? answer?.body?.message ?? `The upload failed (${answer?.status ?? 0}).`,
            };
        }

        // Only the reply of the last chunk confirms that the server merged and
        // staged the file. Any other reply, such as a progress answer after a
        // chunk that was sent again, leaves the upload unconfirmed, and the
        // import would restore an older staged file.
        if (index === total - 1) {
            const mimeType = answer.body?.mime_type;
            if (typeof mimeType !== 'string' || mimeType === '') {
                return { ok: false, message: 'The server did not confirm the upload. Select the file again.' };
            }
            onProgress(100);

            return { ok: true, mimeType };
        }
        onProgress(Math.round(((index + 1) / total) * 100));
    }

    return { ok: false, message: 'The server did not confirm the upload. Select the file again.' };
}
