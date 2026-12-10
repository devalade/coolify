import { router } from '@inertiajs/react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { useRequestFailureToast } from '@/hooks/use-request-failure-toast';
import { Button } from '@/components/ui/button';

interface Props {
    shell?: Shell;
    statuses: number[];
}

const TIMEOUT_STATUSES = [504, 522, 524];

/** Development preview of App\Livewire\Dev\LivewireRequestFailurePreview. */
export default function RequestFailure({ shell, statuses }: Props) {
    const content = <Preview statuses={statuses} />;

    if (shell) {
        return (
            <AppShell shell={shell} title="Request failure preview">
                {content}
            </AppShell>
        );
    }

    return <FailureFrame>{content}</FailureFrame>;
}

function FailureFrame({ children }: { children: React.ReactNode }) {
    useRequestFailureToast();

    return (
        <div className="bg-background text-foreground mx-auto min-h-dvh w-full max-w-3xl px-6 py-12">{children}</div>
    );
}

function Preview({ statuses }: { statuses: number[] }) {
    return (
        <div className="flex flex-col gap-6">
            <div className="flex flex-col gap-2">
                <p className="text-primary text-xs font-semibold tracking-wider uppercase">Development tool</p>
                <h1 className="text-2xl font-semibold">Request failure preview</h1>
                <p className="text-muted-foreground text-sm leading-6">
                    Each button returns proxy-style HTML from a failed request. The page should remain visible and
                    Coolify should show a toast instead of the raw response.
                </p>
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                {statuses.map((status) => (
                    <Button
                        key={status}
                        variant="outline"
                        className="justify-between"
                        onClick={() => router.post(`/__livewire-request-failure/${status}`)}
                    >
                        <span>{TIMEOUT_STATUSES.includes(status) ? 'Gateway timeout' : 'Proxy unavailable'}</span>
                        <span className="text-muted-foreground font-mono text-xs">{status}</span>
                    </Button>
                ))}
            </div>

            <p className="text-muted-foreground text-xs">
                This route is registered only when <code className="font-mono">APP_ENV</code> is local or testing.
            </p>
        </div>
    );
}
