import { useEffect, useRef, useState } from 'react';

import { cn } from '@/lib/utils';

interface ActivityPayload {
    id: number;
    status: 'running' | 'finished' | 'failed';
    output: string;
    exitCode: number | null;
    found: boolean;
    pollActive: boolean;
}

interface ActivityMonitorProps {
    activityId: number | null;
    header?: string | null;
    fullHeight?: boolean;
    showWaiting?: boolean;
    /** Dispatched on window when the activity finishes with exit code 0. */
    finishedEvent?: string;
}

/** The activity log of App\Livewire\ActivityMonitor: it polls the activity and
 *  autoscrolls the output while the process runs. */
export function ActivityMonitor({
    activityId,
    header,
    fullHeight = false,
    showWaiting = true,
    finishedEvent = 'activityFinished',
}: ActivityMonitorProps) {
    const [activity, setActivity] = useState<ActivityPayload | null>(null);
    const log = useRef<HTMLPreElement>(null);
    const autoScroll = useRef(true);

    useEffect(() => {
        if (activityId === null) {
            setActivity(null);

            return;
        }
        let cancelled = false;
        let timer = 0;
        const poll = () => {
            void fetch(`/activity/${activityId}`, { headers: { Accept: 'application/json' } })
                .then(async (response) => (response.ok ? ((await response.json()) as ActivityPayload) : null))
                .then((payload) => {
                    if (cancelled || payload === null) {
                        return;
                    }
                    setActivity(payload);
                    if (!payload.pollActive) {
                        window.clearInterval(timer);
                    }
                    if (payload.status === 'finished') {
                        window.dispatchEvent(new CustomEvent(finishedEvent, { detail: { activityId } }));
                    }
                })
                .catch(() => undefined);
        };
        poll();
        timer = window.setInterval(poll, 1000);

        return () => {
            cancelled = true;
            window.clearInterval(timer);
        };
    }, [activityId, finishedEvent]);

    useEffect(() => {
        if (autoScroll.current && log.current) {
            log.current.scrollTop = log.current.scrollHeight;
        }
    }, [activity?.output]);

    const status =
        activity === null ? null : activity.pollActive ? 'running' : activity.exitCode === 0 ? 'finished' : 'failed';

    return (
        <div
            data-activity-status={status ?? ''}
            className={cn('flex flex-col overflow-hidden', fullHeight && 'h-full')}
        >
            {activity ? (
                <>
                    {header ? (
                        <div className="flex shrink-0 items-center gap-2 pb-2">
                            <h3 className="text-[13px] font-semibold">{header}</h3>
                            {activity.pollActive ? (
                                <span className="text-muted-foreground text-[11px]">running…</span>
                            ) : null}
                        </div>
                    ) : null}
                    <pre
                        ref={log}
                        onScroll={(event) => {
                            const element = event.currentTarget;
                            autoScroll.current = element.scrollTop + element.clientHeight >= element.scrollHeight - 5;
                        }}
                        className={cn(
                            'w-full min-w-0 overflow-y-auto rounded-sm border bg-white px-4 py-2 font-mono text-[12px] whitespace-pre-wrap break-words dark:bg-neutral-900 dark:text-white',
                            fullHeight ? 'min-h-0 flex-1' : 'max-h-96',
                        )}
                    >
                        {activity.output}
                    </pre>
                </>
            ) : showWaiting ? (
                <p className="text-muted-foreground text-[12px]">Waiting for the process to start...</p>
            ) : null}
        </div>
    );
}
