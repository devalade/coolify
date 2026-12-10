import { router } from '@inertiajs/react';
import { toast } from '@ui-sdk/react/toast';
import { useEffect } from 'react';

/** Statuses a proxy answers with when it cannot reach the application. */
const INFRASTRUCTURE_FAILURE_STATUSES = new Set([502, 503, 504, 520, 521, 522, 523, 524, 525, 526, 527, 530]);

/** Minimum time between two toasts, so one failed click does not stack several. */
const TOAST_COOLDOWN_MS = 1500;

/**
 * Shows a toast instead of the raw response page when a request fails with a
 * proxy error (ported from resources/js/livewire-request-failure.js). While an
 * upgrade restarts Coolify, any request can fail, so the page stays quiet.
 */
export function useRequestFailureToast(): void {
    useEffect(() => {
        let lastToastAt = Number.NEGATIVE_INFINITY;

        return router.on('httpException', (event) => {
            const status = event.detail.response.status;
            if (!INFRASTRUCTURE_FAILURE_STATUSES.has(status)) {
                return;
            }
            event.preventDefault();

            const now = Date.now();
            if (now - lastToastAt < TOAST_COOLDOWN_MS) {
                return;
            }
            lastToastAt = now;
            toast.error('Action could not be completed. Coolify did not receive a response. Please try again.');
        });
    }, []);
}
