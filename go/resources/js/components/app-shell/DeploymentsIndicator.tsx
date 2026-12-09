import { Activity } from 'lucide-react';
import { useEffect, useState } from 'react';

import type { ShellDeployment } from './types';

interface DeploymentsIndicatorProps {
    initial: ShellDeployment[];
}

/** The running deployment counter of App\Livewire\DeploymentsIndicator. */
export function DeploymentsIndicator({ initial }: DeploymentsIndicatorProps) {
    const [deployments, setDeployments] = useState<ShellDeployment[]>(initial);

    useEffect(() => {
        const refresh = () => {
            void fetch('/deployments', { headers: { Accept: 'application/json' } })
                .then(async (response) => (response.ok ? ((await response.json()) as ShellDeployment[]) : null))
                .then((items) => {
                    if (items !== null) {
                        setDeployments(items);
                    }
                })
                .catch(() => undefined);
        };
        const timer = window.setInterval(refresh, 15_000);

        return () => window.clearInterval(timer);
    }, []);

    if (deployments.length === 0) {
        return null;
    }

    const first = deployments[0];
    const label =
        deployments.length === 1 ? '1 deployment in progress' : `${deployments.length} deployments in progress`;

    return (
        <a
            href={first.url || '/'}
            aria-label={label}
            title={label}
            className="text-primary hidden h-8 items-center gap-1.5 rounded-lg bg-primary/10 px-2 text-xs font-medium transition-colors hover:bg-primary/15 sm:flex"
        >
            <Activity aria-hidden="true" className="size-3.5" />
            {deployments.length}
        </a>
    );
}
