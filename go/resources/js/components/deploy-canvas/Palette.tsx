import { PanelLeftClose, PanelLeftOpen } from 'lucide-react';

import { cn } from '@/lib/utils';

import { PALETTE, TYPES, type NodeType } from './flow';
import { STEP_ICONS } from './icons';

/** A step in the palette (drag it, or click to add it to the chain), or in the "Add the next step" menu (onPick). */
export function PaletteItem({
    type,
    folded = false,
    onPick,
    onDown,
}: {
    type: NodeType;
    folded?: boolean;
    onPick?: () => void;
    onDown?: (event: React.PointerEvent<HTMLElement>) => void;
}) {
    const step = TYPES[type];
    const Glyph = STEP_ICONS[type];

    return (
        <button
            type="button"
            title={`${step.title}. ${step.sub}`}
            aria-label={step.title}
            data-palette-item={type}
            onClick={onPick}
            onPointerDown={onDown}
            className={cn(
                'hover:bg-accent flex shrink-0 cursor-grab touch-pan-x items-center gap-2.5 rounded-lg px-2 py-1.5 text-left select-none active:cursor-grabbing',
                folded && 'lg:justify-center lg:px-1.5',
            )}
        >
            <span className="bg-muted text-muted-foreground flex size-7 shrink-0 items-center justify-center rounded-md border">
                <Glyph aria-hidden="true" className="size-3.5" />
            </span>
            <span className={cn('min-w-0', folded && 'lg:hidden')}>
                <b className="block truncate text-[12px] font-medium">{step.title}</b>
                <small className="text-muted-foreground hidden truncate text-[10px] lg:block">{step.sub}</small>
            </span>
        </button>
    );
}

/** The Steps panel: a floating list on desktop, a strip above the canvas on small screens. */
export function Palette({
    folded,
    onFold,
    onDown,
    paletteRef,
}: {
    folded: boolean;
    onFold: () => void;
    onDown: (type: NodeType, event: React.PointerEvent<HTMLElement>) => void;
    paletteRef: React.RefObject<HTMLElement | null>;
}) {
    const foldTitle = folded ? 'Show the step names' : 'Collapse the steps';
    const Fold = folded ? PanelLeftOpen : PanelLeftClose;

    return (
        <aside
            ref={paletteRef}
            data-palette
            aria-label="Steps"
            className={cn(
                'bg-card/95 z-10 flex shrink-0 gap-1 overflow-x-auto border-b p-1.5 backdrop-blur-sm',
                'lg:absolute lg:top-3 lg:left-3 lg:max-h-[calc(100%-5.5rem)] lg:flex-col lg:gap-0.5 lg:overflow-x-visible lg:overflow-y-auto lg:rounded-xl lg:border lg:p-2 lg:shadow-sm',
                folded ? 'lg:w-14' : 'lg:w-56',
            )}
        >
            <div className="hidden items-start justify-between gap-2 px-1 pb-1 lg:flex">
                <div className={cn(folded && 'lg:hidden')}>
                    <b className="block text-[13px] font-semibold">Steps</b>
                    <span className="text-muted-foreground text-[11px]">Drag one onto the canvas</span>
                </div>
                <button
                    type="button"
                    title={foldTitle}
                    aria-label={foldTitle}
                    aria-expanded={!folded}
                    onClick={onFold}
                    className="text-muted-foreground hover:bg-accent hover:text-foreground flex size-6 shrink-0 items-center justify-center rounded-md"
                >
                    <Fold aria-hidden="true" className="size-4" />
                </button>
            </div>
            {PALETTE.map(([group, types]) => (
                <div key={group} className="flex shrink-0 gap-1 lg:flex-col lg:gap-0.5">
                    <h4
                        className={cn(
                            'text-muted-foreground hidden px-2 pt-2 pb-0.5 text-[10px] font-semibold tracking-wide uppercase lg:block',
                            folded && 'lg:hidden',
                        )}
                    >
                        {group}
                    </h4>
                    {types.map((type) => (
                        <PaletteItem key={type} type={type} folded={folded} onDown={(event) => onDown(type, event)} />
                    ))}
                </div>
            ))}
        </aside>
    );
}
