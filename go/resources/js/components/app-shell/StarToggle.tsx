import { Star } from 'lucide-react';
import { useEffect, useState } from 'react';

import { postJSON } from '@/components/shared/u11-http';
import { cn } from '@/lib/utils';

import type { ShellStar } from './types';

/** Stars or unstars the resource of the page; starred resources show on the dashboard. */
export function StarToggle({ star }: { star: ShellStar }) {
    const [starred, setStarred] = useState(star.starred);
    const [busy, setBusy] = useState(false);

    useEffect(() => {
        setStarred(star.starred);
    }, [star.kind, star.uuid, star.starred]);

    const toggle = async () => {
        setBusy(true);
        const result = await postJSON<{ starred: boolean }>('/stars/toggle', { kind: star.kind, uuid: star.uuid });
        setBusy(false);
        if (result.ok && result.data) {
            setStarred(result.data.starred);
        }
    };

    return (
        <button
            type="button"
            disabled={busy}
            title={starred ? 'Remove from the dashboard' : 'Add to the dashboard'}
            aria-label={starred ? 'Unstar' : 'Star'}
            aria-pressed={starred}
            onClick={() => void toggle()}
            className={cn(
                'hover:bg-accent flex size-8 shrink-0 items-center justify-center rounded-lg transition-colors disabled:opacity-50',
                starred ? 'text-warning' : 'text-muted-foreground hover:text-foreground',
            )}
        >
            <Star aria-hidden="true" className={cn('size-4', starred && 'fill-current')} />
        </button>
    );
}
