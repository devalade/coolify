import { FlaskConical, Maximize, Minus, Plus, ArrowLeft } from 'lucide-react';
import { useEffect, type ReactNode } from 'react';

import { Button } from '@/components/ui/button';

const iconButton =
    'text-muted-foreground hover:bg-accent hover:text-foreground flex h-7 min-w-7 items-center justify-center rounded-md px-1.5 disabled:pointer-events-none disabled:opacity-50';

/** The browser zoom shortcut in a keydown event (Cmd or Ctrl with +, - or 0), so the canvas can zoom itself instead. */
function zoomShortcut(event: KeyboardEvent): 'in' | 'out' | 'reset' | null {
    if (!(event.ctrlKey || event.metaKey) || event.altKey) {
        return null;
    }
    if (event.key === '+' || event.key === '=') {
        return 'in';
    }
    if (event.key === '-' || event.key === '_') {
        return 'out';
    }

    return event.key === '0' ? 'reset' : null;
}

/** Zoom and fit controls that float in the bottom-left corner of the canvas, with the actions of the canvas after them. */
export function CanvasControls({
    zoom,
    onZoom,
    onFit,
    children,
}: {
    zoom: number;
    onZoom: (z: number) => void;
    onFit: () => void;
    children?: ReactNode;
}) {
    // Cmd or Ctrl with + / - / 0 zoom the canvas instead of the page.
    useEffect(() => {
        const onKeyDown = (event: KeyboardEvent) => {
            const shortcut = event.defaultPrevented ? null : zoomShortcut(event);
            if (shortcut === null) {
                return;
            }
            event.preventDefault();
            onZoom(shortcut === 'in' ? zoom * 1.2 : shortcut === 'out' ? zoom / 1.2 : 1);
        };
        window.addEventListener('keydown', onKeyDown);

        return () => window.removeEventListener('keydown', onKeyDown);
    }, [zoom, onZoom]);

    return (
        <div
            data-canvas-controls
            className="bg-card/90 absolute bottom-3 left-3 z-20 flex max-w-[calc(100%-1.5rem)] items-center gap-0.5 rounded-lg border p-0.5 shadow-sm backdrop-blur-sm"
        >
            <button
                type="button"
                className={iconButton}
                title="Zoom out"
                aria-label="Zoom out"
                onClick={() => onZoom(zoom / 1.2)}
            >
                <Minus aria-hidden="true" className="size-3.5" />
            </button>
            <button
                type="button"
                className={`${iconButton} w-12 text-[12px] font-medium tabular-nums`}
                title="Reset zoom to 100%"
                onClick={() => onZoom(1)}
            >
                {Math.round(zoom * 100)}%
            </button>
            <button
                type="button"
                className={iconButton}
                title="Zoom in"
                aria-label="Zoom in"
                onClick={() => onZoom(zoom * 1.2)}
            >
                <Plus aria-hidden="true" className="size-3.5" />
            </button>
            <span aria-hidden="true" className="bg-border mx-0.5 h-4 w-px" />
            <button
                type="button"
                className={iconButton}
                title="Fit to screen"
                aria-label="Fit to screen"
                onClick={onFit}
            >
                <Maximize aria-hidden="true" className="size-3.5" />
            </button>
            {children === undefined ? null : (
                <div className="border-border ml-0.5 flex items-center gap-2 border-l pr-0.5 pl-2">{children}</div>
            )}
        </div>
    );
}

export function BetaBadge() {
    return (
        <span
            role="img"
            aria-label="Beta"
            title="Beta"
            className="text-brand inline-flex shrink-0 cursor-help items-center justify-center rounded-full p-0.5"
        >
            <FlaskConical aria-hidden="true" className="size-4" />
        </span>
    );
}

/** Back to the environment that opened the canvas, the beta mark, and Reset. */
export function CanvasActions({ backHref, onReset }: { backHref: string | null; onReset: () => void }) {
    return (
        <>
            {backHref === null ? null : (
                <Button
                    variant="ghost"
                    size="icon"
                    className="size-7"
                    title="Back to the environment"
                    aria-label="Back to the environment"
                    render={<a href={backHref} />}
                >
                    <ArrowLeft aria-hidden="true" />
                </Button>
            )}
            <BetaBadge />
            <Button
                type="button"
                variant="outline"
                size="sm"
                className="h-7 px-2 text-[12px]"
                title="Start again with an empty canvas"
                onClick={onReset}
            >
                Reset
            </Button>
        </>
    );
}
