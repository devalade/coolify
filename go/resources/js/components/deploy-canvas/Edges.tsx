import { nodeById, planOf } from './flow';
import { PORT_Y, CARD_W, type Line, type Point } from './use-deploy-canvas';
import type { Canvas } from './types';

/** A bezier from an output port to an input port. */
export function curve(a: Point, b: Point): string {
    const dx = Math.max(40, Math.abs(b.x - a.x) / 2);

    return `M ${a.x} ${a.y} C ${a.x + dx} ${a.y}, ${b.x - dx} ${b.y}, ${b.x} ${b.y}`;
}

interface Drawn {
    key: string;
    d: string;
    cls: 'flow' | 'live' | null;
    edge: { from: string; to: string } | null;
}

/** The lines: connections (click one to remove it), every resource line into Deploy, the result pill's line, and the line being dragged. */
export function Edges({ cv }: { cv: Canvas }) {
    const { flow, sizes, runState, result } = cv;
    const out = (id: string): Point => {
        const node = nodeById(id, flow);

        return { x: (node?.x ?? 0) + (sizes[id]?.w ?? CARD_W), y: (node?.y ?? 0) + PORT_Y };
    };
    const into = (id: string): Point => {
        const node = nodeById(id, flow);

        return { x: node?.x ?? 0, y: (node?.y ?? 0) + PORT_Y };
    };

    const lines: Drawn[] = [];
    for (const edge of flow.edges) {
        const a = nodeById(edge.from, flow);
        const b = nodeById(edge.to, flow);
        if (a === undefined || b === undefined) {
            continue;
        }
        const state = runState[edge.to]?.state;
        const cls =
            state === 'running' ? 'flow' : runState[edge.from]?.state === 'done' && state !== undefined ? 'live' : null;
        // Start's connection to the first Server cannot be removed.
        const removable = !(edge.from === 'start' && edge.to === 'server');
        lines.push({
            key: `${edge.from}>${edge.to}`,
            d: curve(out(a.id), into(b.id)),
            cls,
            edge: removable ? edge : null,
        });
    }
    const plan = planOf(flow);
    const deployState = plan.deploy === null ? undefined : runState[plan.deploy.id]?.state;
    if (plan.deploy !== null) {
        for (const { end } of plan.lines) {
            lines.push({
                key: `${end.id}>deploy`,
                d: curve(out(end.id), into(plan.deploy.id)),
                cls: deployState === 'running' ? 'flow' : deployState === 'done' ? 'live' : null,
                edge: null,
            });
        }
    }
    const after = result === null ? undefined : nodeById(result.after, flow);
    if (after !== undefined) {
        const a = out(after.id);
        lines.push({ key: 'result', d: curve(a, { x: a.x + 72, y: a.y }), cls: 'live', edge: null });
    }
    const dragged: Line | null = cv.temp ?? cv.pendingLine;

    return (
        <svg data-edges className="pointer-events-none absolute top-0 left-0 size-px overflow-visible">
            {lines.map((line) => (
                <g key={line.key}>
                    {line.edge === null ? null : (
                        <path
                            d={line.d}
                            fill="none"
                            stroke="transparent"
                            strokeWidth={16}
                            style={{ pointerEvents: 'stroke' }}
                            className="cursor-pointer"
                            onClick={() => line.edge !== null && cv.removeEdge(line.edge)}
                        >
                            <title>Click to remove this connection</title>
                        </path>
                    )}
                    <path
                        d={line.d}
                        fill="none"
                        strokeWidth={2}
                        strokeLinecap="round"
                        className={
                            line.cls === 'live'
                                ? 'stroke-emerald-500'
                                : line.cls === 'flow'
                                  ? 'stroke-amber-500'
                                  : 'stroke-muted-foreground/50'
                        }
                        strokeDasharray={line.cls === 'flow' ? '6 6' : undefined}
                    >
                        {line.cls === 'flow' ? (
                            <animate
                                attributeName="stroke-dashoffset"
                                from="12"
                                to="0"
                                dur="0.6s"
                                repeatCount="indefinite"
                            />
                        ) : null}
                    </path>
                </g>
            ))}
            {dragged === null ? null : (
                <path
                    d={curve(dragged.a, dragged.b)}
                    fill="none"
                    strokeWidth={2}
                    strokeDasharray="5 5"
                    className="stroke-primary"
                />
            )}
        </svg>
    );
}
