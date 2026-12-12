import { ExternalLink, X } from 'lucide-react';
import { useEffect, useRef } from 'react';

import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';

import type { StepState } from './run';
import type { Canvas } from './types';

const lightClass: Record<StepState, string> = {
    '': 'bg-muted-foreground/30',
    running: 'bg-amber-500 animate-pulse',
    done: 'bg-emerald-500',
    failed: 'bg-destructive',
};

/** "Docker image · nginx #2" to "nginx #2"; the full name is the tooltip. */
const short = (label: string): string => (label.includes(' · ') ? label.slice(label.indexOf(' · ') + 3) : label);

/** Run panel: the steps as status lights, then the logs ("Steps", and a tab per deployed resource). */
export function RunPanel({ cv }: { cv: Canvas }) {
    const { run, setRun } = cv;
    const logRef = useRef<HTMLPreElement>(null);
    const pane = run.panes.find((item) => item.key === run.active);
    const lineCount = pane?.lines.length ?? 0;

    // Follow the end of the log, unless it was scrolled up.
    const followRef = useRef(true);
    useEffect(() => {
        const box = logRef.current;
        if (box !== null && followRef.current) {
            box.scrollTop = box.scrollHeight;
        }
    }, [lineCount, run.active]);

    if (!run.open) {
        return null;
    }

    return (
        <aside
            aria-label="Run"
            className="bg-card absolute inset-x-3 top-14 bottom-14 z-20 flex flex-col overflow-hidden rounded-xl border shadow-lg sm:inset-x-auto sm:top-3 sm:right-3 sm:bottom-3 sm:w-[24rem] lg:bottom-3"
        >
            <header className="flex items-start justify-between gap-2 border-b px-3 py-2.5">
                <div className="min-w-0">
                    <b className="block text-[13px] font-semibold">{run.title}</b>
                    <span className="text-muted-foreground block truncate text-[11px]">{run.sub}</span>
                </div>
                <button
                    type="button"
                    title="Close"
                    aria-label="Close the run"
                    className="text-muted-foreground hover:bg-accent hover:text-foreground flex size-6 shrink-0 items-center justify-center rounded-md"
                    onClick={() => {
                        if (cv.running === false) {
                            setRun((prev) => ({ ...prev, open: false }));
                        }
                    }}
                >
                    <X aria-hidden="true" className="size-3.5" />
                </button>
            </header>
            <div className="flex max-h-56 shrink-0 flex-col gap-1 overflow-y-auto border-b p-2.5">
                {run.steps.map((step) => (
                    <div key={step.id} data-step-state={step.state} className="flex items-start gap-2">
                        <i className={cn('mt-1 size-2 shrink-0 rounded-full', lightClass[step.state])} />
                        <div className="min-w-0 text-[12px] leading-tight">
                            <span className="block truncate font-medium">{step.label}</span>
                            <small className="text-muted-foreground block text-[11px]">{step.message}</small>
                        </div>
                    </div>
                ))}
            </div>
            {run.panes.length > 1 ? (
                <div role="tablist" className="flex shrink-0 gap-1 overflow-x-auto border-b p-1.5">
                    {run.panes.map((item) => (
                        <button
                            key={item.key}
                            type="button"
                            role="tab"
                            aria-selected={run.active === item.key}
                            title={`${item.label}${item.status === '' ? '' : `: ${item.status}`}`}
                            onClick={() =>
                                setRun((prev) => ({
                                    ...prev,
                                    active: item.key,
                                    openHref:
                                        item.href !== ''
                                            ? item.href
                                            : prev.defaultHref !== ''
                                              ? prev.defaultHref
                                              : prev.openHref,
                                }))
                            }
                            className={cn(
                                'flex shrink-0 items-center gap-1.5 rounded-md px-2 py-1 text-[11px] font-medium',
                                run.active === item.key ? 'bg-accent' : 'text-muted-foreground hover:bg-accent/60',
                            )}
                        >
                            <i className={cn('size-1.5 rounded-full', lightClass[item.state])} />
                            <span className="max-w-28 truncate">{short(item.label)}</span>
                        </button>
                    ))}
                </div>
            ) : null}
            <pre
                ref={logRef}
                data-logs={run.active ?? undefined}
                onScroll={(event) => {
                    const box = event.currentTarget;
                    followRef.current = box.scrollTop + box.clientHeight >= box.scrollHeight - 30;
                }}
                className="bg-log text-fg-dim min-h-16 flex-1 overflow-auto p-2.5 font-mono text-[11px] leading-relaxed whitespace-pre-wrap"
            >
                {(pane?.lines ?? []).map((line, index) => (
                    <span
                        key={index}
                        className={cn(
                            'block',
                            line.cls === 'err' && 'text-red-400',
                            line.cls === 'dim' && 'opacity-60',
                        )}
                    >
                        {line.text}
                    </span>
                ))}
            </pre>
            {run.showOpen ? (
                <footer className="flex justify-end border-t p-2">
                    <Button
                        variant="outline"
                        size="sm"
                        render={<a href={run.openHref} target="_blank" rel="noopener noreferrer" />}
                    >
                        Open
                        <ExternalLink aria-hidden="true" />
                    </Button>
                </footer>
            ) : null}
        </aside>
    );
}
