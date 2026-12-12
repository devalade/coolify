import { Info, X } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';

import { Button } from '@/components/ui/button';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { cn } from '@/lib/utils';

import { ExternalLink } from 'lucide-react';

import { CanvasActions, CanvasControls } from './CanvasControls';
import { Edges } from './Edges';
import { load, nodeById, save } from './flow';
import { Palette, PaletteItem } from './Palette';
import { RunPanel } from './RunPanel';
import { StepCard } from './StepCard';
import { CARD_W, PORT_Y, useDeployCanvas } from './use-deploy-canvas';

/** The deploy canvas: the step palette, the canvas with the step cards, the run panel and the zoom controls. */
export function DeployCanvas({ canAdd }: { canAdd: boolean }) {
    const rootRef = useRef<HTMLDivElement>(null);
    const viewportRef = useRef<HTMLDivElement>(null);
    const paletteRef = useRef<HTMLElement>(null);
    const cv = useDeployCanvas({ rootRef, viewportRef, paletteRef, canAdd });
    // Palette: full or icons only.
    const [folded, setFolded] = useState(() => load('collapsed') === true);
    // Small screens: a notice that the canvas is not optimized for mobile. Closed once, it stays closed.
    const [noticeOpen, setNoticeOpen] = useState(() => load('mobile-notice-dismissed') !== true);
    const [confirmReset, setConfirmReset] = useState(false);

    const backHref = cv.target === null ? null : `/project/${cv.target.project}/environment/${cv.target.environment}`;
    const resultNode = cv.result === null ? undefined : nodeById(cv.result.after, cv.flow);
    const { closeMenu } = cv;

    useEffect(() => {
        const onKeyDown = (event: KeyboardEvent) => {
            if (event.key === 'Escape') {
                closeMenu();
            }
        };
        window.addEventListener('keydown', onKeyDown);

        return () => window.removeEventListener('keydown', onKeyDown);
    }, [closeMenu]);

    const toggleFolded = () => {
        save('collapsed', !folded);
        setFolded(!folded);
    };
    const closeNotice = () => {
        save('mobile-notice-dismissed', true);
        setNoticeOpen(false);
    };

    return (
        <div
            ref={rootRef}
            data-deploy-canvas
            className="bg-background relative flex h-[calc(100dvh-3rem)] min-h-[28rem] flex-col overflow-hidden"
        >
            {noticeOpen ? (
                <div role="note" className="bg-card flex items-start gap-2 border-b px-3 py-2 text-[11px] lg:hidden">
                    <Info aria-hidden="true" className="text-muted-foreground mt-0.5 size-3.5 shrink-0" />
                    <p className="min-w-0 flex-1 leading-snug">
                        The canvas is not optimized for mobile yet. It works best on a larger screen.
                        {cv.target === null ? null : (
                            <>
                                {' On a phone, use the '}
                                <a className="underline" href={`${backHref ?? ''}/new`}>
                                    New resource page
                                </a>
                                .
                            </>
                        )}
                    </p>
                    <button
                        type="button"
                        title="Close"
                        aria-label="Close this notice"
                        className="text-muted-foreground shrink-0"
                        onClick={closeNotice}
                    >
                        <X aria-hidden="true" className="size-3.5" />
                    </button>
                </div>
            ) : null}

            <Palette folded={folded} onFold={toggleFolded} onDown={cv.dragFromPalette} paletteRef={paletteRef} />

            <section data-stage className="relative min-h-0 flex-1">
                <div
                    ref={viewportRef}
                    data-viewport
                    className="absolute inset-0 touch-none overflow-hidden data-[panning=true]:cursor-grabbing"
                    style={{
                        backgroundImage:
                            'radial-gradient(circle, color-mix(in oklab, var(--muted-foreground) 35%, transparent) 1px, transparent 1.2px)',
                        backgroundSize: `${20 * cv.view.z}px ${20 * cv.view.z}px`,
                        backgroundPosition: `${cv.view.x}px ${cv.view.y}px`,
                    }}
                >
                    <div
                        data-world
                        className="absolute top-0 left-0 size-px origin-top-left"
                        style={{ transform: `translate(${cv.view.x}px, ${cv.view.y}px) scale(${cv.view.z})` }}
                    >
                        <Edges cv={cv} />
                        {cv.flow.nodes.map((node) => (
                            <StepCard key={node.id} node={node} cv={cv} />
                        ))}
                        {resultNode === undefined || cv.result === null ? null : (
                            <div
                                data-result-pill
                                className="bg-card absolute flex h-[38px] items-center gap-2 rounded-full border px-3 text-[12px] shadow-sm"
                                style={{
                                    left: resultNode.x + (cv.sizes[resultNode.id]?.w ?? CARD_W) + 72,
                                    top: resultNode.y + PORT_Y - 19,
                                }}
                                onPointerDown={(event) => event.stopPropagation()}
                            >
                                {cv.result.urls.length > 0 ? (
                                    cv.result.urls.slice(0, 3).map((url) => (
                                        <a
                                            key={url}
                                            href={url}
                                            target="_blank"
                                            rel="noopener noreferrer"
                                            title={`Open ${url}`}
                                            className="text-primary flex items-center gap-1 hover:underline"
                                        >
                                            {url.replace(/^https?:\/\//, '')}
                                            <ExternalLink aria-hidden="true" className="size-3" />
                                        </a>
                                    ))
                                ) : (
                                    <a
                                        href={cv.result.href}
                                        target="_blank"
                                        rel="noopener noreferrer"
                                        className="text-primary hover:underline"
                                    >
                                        Open in Coolify
                                    </a>
                                )}
                                <button
                                    type="button"
                                    title="Hide"
                                    aria-label="Hide the result"
                                    className="text-muted-foreground hover:text-foreground"
                                    onClick={cv.hideResult}
                                >
                                    <X aria-hidden="true" className="size-3.5" />
                                </button>
                            </div>
                        )}
                    </div>
                </div>

                <RunPanel cv={cv} />

                {cv.menu === null ? null : (
                    <div
                        role="menu"
                        aria-label="Add the next step"
                        className="bg-popover absolute z-30 flex w-56 flex-col gap-0.5 rounded-lg border p-1.5 shadow-md"
                        style={{ left: cv.menu.left, top: cv.menu.top }}
                    >
                        <h5 className="text-muted-foreground px-2 pt-1 pb-0.5 text-[10px] font-semibold tracking-wide uppercase">
                            Add the next step
                        </h5>
                        {cv.menu.valid.map((type) => (
                            <PaletteItem key={type} type={type} onPick={() => cv.pickNext(type)} />
                        ))}
                    </div>
                )}

                {cv.toast === null ? null : (
                    <div
                        role="status"
                        className={cn(
                            'bg-popover absolute bottom-14 left-1/2 z-30 max-w-[calc(100%-1.5rem)] -translate-x-1/2 rounded-lg border px-3 py-2 text-[12px] shadow-md',
                            cv.toast.bad && 'border-destructive/50 text-destructive',
                        )}
                    >
                        {cv.toast.text}
                    </div>
                )}

                <CanvasControls zoom={cv.view.z} onZoom={cv.zoomTo} onFit={cv.fit}>
                    <CanvasActions backHref={backHref} onReset={() => cv.running === false && setConfirmReset(true)} />
                </CanvasControls>
            </section>

            <Dialog open={confirmReset} onOpenChange={setConfirmReset}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Start again?</DialogTitle>
                        <DialogDescription>
                            The canvas goes back to an empty Start and Server. Resources already created stay in
                            Coolify.
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={() => setConfirmReset(false)}>
                            Cancel
                        </Button>
                        <Button
                            type="button"
                            onClick={() => {
                                setConfirmReset(false);
                                cv.resetCanvas();
                            }}
                        >
                            Reset the canvas
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}
