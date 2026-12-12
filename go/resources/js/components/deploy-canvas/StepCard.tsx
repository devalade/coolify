import { X } from 'lucide-react';
import { useLayoutEffect, useRef, useState } from 'react';

import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';

import { logoOf, nextOf, planOf, prevOf, resourceLabel, sourceAbove, TYPES, type FlowNode } from './flow';
import { STEP_ICONS } from './icons';
import { StepField } from './StepField';
import type { Canvas } from './types';

/** A step card: header (drag handle), fields, ports, and its run status. */
export function StepCard({ node, cv }: { node: FlowNode; cv: Canvas }) {
    const type = TYPES[node.type];
    const state = cv.runState[node.id];
    const plan = planOf(cv.flow);
    const logo = logoOf(node);
    const [broken, setBroken] = useState<Record<string, boolean>>({});
    const Glyph = STEP_ICONS[node.type];
    const fields = type.fields.filter((field) => field.show === undefined || field.show(node.data));
    // Start, Deploy and the first Server stay.
    const removable = node.type !== 'start' && node.type !== 'deploy' && node.id !== 'server';
    const hasOut = nextOf(node.id, cv.flow) !== undefined || plan.lines.some((line) => line.end.id === node.id);
    const hasIn = prevOf(node.id, cv.flow) !== undefined || (node.type === 'deploy' && plan.lines.length > 0);
    // Blank canvas: the Server ring pulses and a hint shows where to drag a step.
    const blank =
        node.id === 'server' && cv.flow.nodes.every((other) => ['start', 'server', 'deploy'].includes(other.type));

    const cardRef = useRef<HTMLDivElement>(null);
    const { reportSize, forgetSize } = cv;
    useLayoutEffect(() => {
        const element = cardRef.current;
        if (element === null) {
            return undefined;
        }
        const measure = () => reportSize(node.id, element.offsetWidth, element.offsetHeight);
        measure();
        const observer = new ResizeObserver(measure);
        observer.observe(element);

        return () => {
            observer.disconnect();
            forgetSize(node.id);
        };
    }, [node.id, reportSize, forgetSize]);

    const logoSrc = logo === null ? null : broken[logo.src] === true ? logo.fallback : logo.src;
    const showLogo = logo !== null && logoSrc !== null && broken[logoSrc] !== true;

    return (
        <div
            ref={cardRef}
            data-node-id={node.id}
            data-node-type={node.type}
            data-state={state?.state}
            className={cn(
                'bg-card absolute w-[296px] rounded-xl border shadow-sm transition-shadow',
                state?.state === 'running' && 'border-amber-500/70 ring-2 ring-amber-500/25',
                state?.state === 'done' && 'border-emerald-500/60',
                state?.state === 'failed' && 'border-destructive ring-destructive/20 ring-2',
                cv.invalid[node.id] === true && 'border-destructive ring-destructive/20 ring-2',
                cv.dropTarget === node.id && 'border-primary ring-primary/30 ring-2',
                blank && 'border-primary/60',
            )}
            style={{ left: node.x, top: node.y }}
        >
            <div
                className="flex h-[52px] cursor-grab touch-none items-center gap-2.5 border-b px-3 select-none active:cursor-grabbing"
                onPointerDown={(event) => cv.dragNode(node, event)}
            >
                <span
                    className={cn(
                        'bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center overflow-hidden rounded-lg border',
                        showLogo && 'bg-background',
                        showLogo && logo.padded && 'p-1',
                    )}
                >
                    {showLogo ? (
                        <>
                            <img
                                alt=""
                                draggable={false}
                                src={logoSrc}
                                className={cn('size-full object-contain', logo.dark !== null && 'dark:hidden')}
                                onError={() => setBroken((prev) => ({ ...prev, [logo.src]: true }))}
                            />
                            {logo.dark === null ? null : (
                                <img
                                    alt=""
                                    draggable={false}
                                    src={logo.dark}
                                    className="hidden size-full object-contain dark:block"
                                />
                            )}
                        </>
                    ) : (
                        <Glyph aria-hidden="true" className="size-4" />
                    )}
                </span>
                <div className="min-w-0 flex-1">
                    <b className="block truncate text-[13px] font-semibold">{type.title}</b>
                    <small className="text-muted-foreground block truncate text-[11px]">{type.sub}</small>
                </div>
                {removable ? (
                    <button
                        type="button"
                        title="Remove step"
                        aria-label={`Remove ${type.title}`}
                        className="text-muted-foreground hover:bg-accent hover:text-foreground flex size-6 shrink-0 items-center justify-center rounded-md"
                        onPointerDown={(event) => event.stopPropagation()}
                        onClick={() => cv.removeNode(node.id)}
                    >
                        <X aria-hidden="true" className="size-3.5" />
                    </button>
                ) : null}
            </div>
            <div className="flex flex-col gap-2.5 p-3">
                {fields.map((field, index) => (
                    <StepField key={`${field.key}-${index}`} node={node} field={field} cv={cv} />
                ))}
                {node.type === 'deploy' ? (
                    <>
                        {plan.lines.length === 0 ? (
                            <p className="text-muted-foreground text-[11px] leading-snug">
                                Every resource you connect to a Server shows here.
                            </p>
                        ) : (
                            <ul className="flex flex-col gap-1">
                                {plan.lines.map(({ source }) => (
                                    <li
                                        key={source.id}
                                        className="bg-muted/60 truncate rounded-md px-2 py-1 text-[11px] font-medium"
                                    >
                                        {resourceLabel(source)}
                                    </li>
                                ))}
                            </ul>
                        )}
                        {/* Save only creates the resources in Coolify; Deploy also starts them. */}
                        <div className="flex gap-2">
                            <Button
                                type="button"
                                variant="outline"
                                size="sm"
                                className="flex-1"
                                disabled={cv.running !== false}
                                title="Create the resources in Coolify without starting them"
                                onClick={() => void cv.runFlow('save')}
                            >
                                {cv.running === 'save' ? 'Working…' : 'Save only'}
                            </Button>
                            <Button
                                type="button"
                                size="sm"
                                className="flex-1"
                                disabled={cv.running !== false}
                                title="Create the resources and deploy them"
                                onClick={() => void cv.runFlow('deploy')}
                            >
                                {cv.running === 'deploy' ? 'Working…' : 'Deploy'}
                            </Button>
                        </div>
                    </>
                ) : null}
                {type.stage === 'config' && sourceAbove(node.id, cv.flow) === null ? (
                    <p className="text-muted-foreground text-[11px] leading-snug">Connect it after a source step.</p>
                ) : null}
            </div>
            {node.type === 'start' ? null : (
                <span
                    aria-hidden="true"
                    className={cn(
                        'bg-card absolute top-[21px] -left-[5px] size-2.5 rounded-full border-2',
                        hasIn ? 'border-primary bg-primary' : 'border-muted-foreground/60',
                    )}
                />
            )}
            {state?.message === undefined || state.message === '' ? null : (
                <div
                    className={cn(
                        'border-t px-3 py-1.5 text-[11px] leading-snug',
                        state.state === 'done' && 'text-emerald-600 dark:text-emerald-400',
                        state.state === 'failed' && 'text-destructive',
                        state.state === 'running' && 'text-amber-600 dark:text-amber-400',
                    )}
                >
                    {state.message}
                </div>
            )}
            {node.type === 'deploy' ? null : (
                <span
                    role="button"
                    tabIndex={-1}
                    aria-label={`Drag from ${type.title} to connect the next step`}
                    title="Drag to connect the next step"
                    className={cn(
                        'absolute top-[16px] -right-[10px] size-5 cursor-crosshair touch-none rounded-full',
                        'after:bg-card after:absolute after:inset-[5px] after:rounded-full after:border-2 after:content-[""]',
                        hasOut || cv.armed === node.id
                            ? 'after:border-primary after:bg-primary'
                            : 'after:border-muted-foreground/60',
                        blank && 'after:ring-primary/40 after:ring-4',
                    )}
                    onPointerDown={(event) => cv.startConnect(node, event)}
                />
            )}
            {blank ? (
                <div className="text-muted-foreground pointer-events-none absolute top-[18px] left-full ml-5 w-44 text-[12px]">
                    <span className="bg-card/80 rounded-md border border-dashed px-2 py-1">
                        Drag and drop to add a step
                    </span>
                </div>
            ) : null}
        </div>
    );
}
