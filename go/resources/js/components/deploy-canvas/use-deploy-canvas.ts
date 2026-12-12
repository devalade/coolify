import { useCallback, useEffect, useRef, useState, type RefObject } from 'react';

import { freeSpot, clampZoom, type Box, type View } from './geometry';
import {
    canFollow,
    defaults,
    fresh,
    load,
    multiOut,
    nextOf,
    nodeById,
    outsOf,
    planOf,
    readFlow,
    readView,
    save,
    STORE,
    targetFrom,
    TYPES,
    uid,
    uniqueLabels,
    withoutSecrets,
    withTarget,
    type Flow,
    type FlowEdge,
    type FlowNode,
    type Field,
    type NodeType,
    type Target,
} from './flow';
import { invalidateList } from './lists';
import { runPlan, validatePlan, type LogClass, type RunAction, type RunHost, type StepState } from './run';
import { usePanZoom } from './use-pan-zoom';

/** Header centre of a card, in px, so the UI scale does not move the ports. */
export const PORT_Y = 26;
export const CARD_W = 296;
/**
 * Where the canvas opens. Wide screens start the first card right of the
 * floating Steps panel; phones zoom out so a card and the next one are in view.
 */
function defaultView(): View {
    if (window.matchMedia('(min-width: 1024px)').matches) {
        return { x: 272, y: 40, z: 1 };
    }

    return window.matchMedia('(min-width: 768px)').matches ? { x: 40, y: 40, z: 1 } : { x: 12, y: 20, z: 0.6 };
}

export interface Point {
    x: number;
    y: number;
}
export interface Size {
    w: number;
    h: number;
}
export interface Line {
    a: Point;
    b: Point;
}
export interface NodeRun {
    state: StepState;
    message: string;
}
export interface Pane {
    key: string;
    label: string;
    href: string;
    state: StepState;
    status: string;
    lines: Array<{ text: string; cls: LogClass }>;
}
export interface RunPanel {
    open: boolean;
    title: string;
    sub: string;
    steps: Array<{ id: string; label: string; state: StepState; message: string }>;
    panes: Pane[];
    active: string | null;
    defaultHref: string;
    openHref: string;
    showOpen: boolean;
}
export interface Menu {
    prev: string;
    valid: NodeType[];
    p: Point;
    left: number;
    top: number;
}
export interface Result {
    after: string;
    urls: string[];
    href: string;
}
export interface Toast {
    text: string;
    bad: boolean;
}

const widthIn = (sizes: Record<string, Size>, node: FlowNode): number => sizes[node.id]?.w ?? CARD_W;
const heightIn = (sizes: Record<string, Size>, node: FlowNode): number => sizes[node.id]?.h ?? 160;
const boxIn = (sizes: Record<string, Size>, node: FlowNode): Box => ({
    x: node.x,
    y: node.y,
    w: widthIn(sizes, node),
    h: heightIn(sizes, node),
});

const emptyRun = (): RunPanel => ({
    open: false,
    title: 'Deploy',
    sub: '',
    steps: [],
    panes: [],
    active: null,
    defaultHref: '',
    openHref: '',
    showOpen: false,
});

const readResult = (value: unknown): Result | null => {
    if (typeof value !== 'object' || value === null) {
        return null;
    }
    const { after, urls, href } = value as Record<string, unknown>;

    return typeof after === 'string' && typeof href === 'string' && Array.isArray(urls)
        ? { after, href, urls: urls.filter((url): url is string => typeof url === 'string') }
        : null;
};

/** The view a pane gives the Open link: its own page, or the default one. */
function withOpenHref(run: RunPanel): RunPanel {
    const pane = run.panes.find((item) => item.key === run.active);
    const href = pane?.href !== undefined && pane.href !== '' ? pane.href : run.defaultHref;

    return href === '' ? run : { ...run, openHref: href };
}

interface Options {
    rootRef: RefObject<HTMLDivElement | null>;
    viewportRef: RefObject<HTMLDivElement | null>;
    paletteRef: RefObject<HTMLElement | null>;
    canAdd: boolean;
}

/** The state of the open canvas and what the steps do to it (add, connect, run). */
export function useDeployCanvas({ rootRef, viewportRef, paletteRef, canAdd }: Options) {
    const [target] = useState<Target | null>(() => targetFrom(window.location.search));
    const [flow, setFlowState] = useState<Flow>(() => {
        // A deployed canvas starts empty on the next visit.
        if (load('deployed') === true) {
            save('flow', null);
            save('result', null);
            save('deployed', false);
        }

        return withTarget(readFlow(load('flow')), target);
    });
    const [view, setViewState] = useState<View>(() => readView(load('view')) ?? defaultView());
    const [runState, setRunState] = useState<Record<string, NodeRun>>({});
    const [invalid, setInvalid] = useState<Record<string, true>>({});
    const [result, setResult] = useState<Result | null>(() => readResult(load('result')));
    const [running, setRunning] = useState<false | RunAction>(false);
    const [sizes, setSizes] = useState<Record<string, Size>>({});
    const [menu, setMenu] = useState<Menu | null>(null);
    const [pendingLine, setPendingLine] = useState<Line | null>(null);
    const [temp, setTemp] = useState<Line | null>(null);
    const [armed, setArmed] = useState<string | null>(null);
    const [dropTarget, setDropTarget] = useState<string | null>(null);
    const [toast, setToastState] = useState<Toast | null>(null);
    const [run, setRun] = useState<RunPanel>(emptyRun);

    const flowRef = useRef(flow);
    const viewRef = useRef(view);
    const sizesRef = useRef(sizes);
    const runningRef = useRef(running);
    const runRef = useRef(run);
    const settleRef = useRef(new Set<string>());
    const mountRef = useRef(0);
    const toastTimer = useRef(0);
    flowRef.current = flow;
    viewRef.current = view;
    sizesRef.current = sizes;
    runningRef.current = running;
    runRef.current = run;

    const setFlow = useCallback((next: Flow) => {
        flowRef.current = next;
        setFlowState(next);
    }, []);
    const commitView = useCallback((next: View) => {
        viewRef.current = next;
        setViewState(next);
    }, []);

    // A structural change redraws the cards, which clears their invalid marks.
    const redraw = useCallback(() => setInvalid({}), []);

    const toastMessage = useCallback((message: string, bad = false) => {
        setToastState({ text: message, bad });
        window.clearTimeout(toastTimer.current);
        toastTimer.current = window.setTimeout(() => setToastState(null), bad ? 4200 : 2600);
    }, []);

    const closeMenu = useCallback(() => {
        setMenu(null);
        setPendingLine(null);
    }, []);

    // The canvases of earlier mounts stop writing here.
    useEffect(() => {
        mountRef.current += 1;
        const toastTimerId = toastTimer;

        return () => {
            mountRef.current += 1;
            window.clearTimeout(toastTimerId.current);
        };
    }, []);

    // Save the flow (without secrets) and the view, 200 ms after a change.
    useEffect(() => {
        const timer = window.setTimeout(() => {
            localStorage.setItem(`${STORE}:flow`, JSON.stringify(withoutSecrets(flow)));
            localStorage.setItem(`${STORE}:view`, JSON.stringify(view));
        }, 200);

        return () => window.clearTimeout(timer);
    }, [flow, view]);

    // ── Geometry ───────────────────────────────────────────────────────
    const widthOf = (node: FlowNode): number => widthIn(sizesRef.current, node);
    const heightOf = (node: FlowNode): number => heightIn(sizesRef.current, node);
    const boxOf = (node: FlowNode): Box => boxIn(sizesRef.current, node);

    const toWorld = useCallback(
        (cx: number, cy: number): Point => {
            const rect = viewportRef.current?.getBoundingClientRect();
            const current = viewRef.current;

            return rect === undefined
                ? { x: cx, y: cy }
                : { x: (cx - rect.left - current.x) / current.z, y: (cy - rect.top - current.y) / current.z };
        },
        [viewportRef],
    );

    // The part of the viewport that the floating Steps panel does not cover.
    const openArea = useCallback(() => {
        const rect = viewportRef.current?.getBoundingClientRect();
        const palette = paletteRef.current?.getBoundingClientRect();
        if (rect === undefined) {
            return { left: 0, width: 0, height: 0 };
        }
        const left = palette !== undefined && palette.bottom > rect.top ? Math.max(0, palette.right - rect.left) : 0;

        return { left, width: rect.width - left, height: rect.height };
    }, [viewportRef, paletteRef]);

    const fit = useCallback(() => {
        const nodes = flowRef.current.nodes;
        if (nodes.length === 0 || viewportRef.current === null) {
            return;
        }
        let minX = Infinity;
        let minY = Infinity;
        let maxX = -Infinity;
        let maxY = -Infinity;
        for (const node of nodes) {
            const size = sizesRef.current[node.id];
            minX = Math.min(minX, node.x);
            minY = Math.min(minY, node.y);
            maxX = Math.max(maxX, node.x + (size?.w ?? 280));
            maxY = Math.max(maxY, node.y + (size?.h ?? 120));
        }
        const pill = rootRef.current?.querySelector<HTMLElement>('[data-result-pill]');
        if (pill !== null && pill !== undefined) {
            maxX = Math.max(maxX, pill.offsetLeft + pill.offsetWidth);
            maxY = Math.max(maxY, pill.offsetTop + pill.offsetHeight);
        }
        const area = openArea();
        const pad = 60;
        const z = clampZoom(
            Math.min(1.2, Math.min((area.width - pad * 2) / (maxX - minX), (area.height - pad * 2) / (maxY - minY))),
        );
        commitView({
            z,
            x: area.left + (area.width - (maxX - minX) * z) / 2 - minX * z,
            y: (area.height - (maxY - minY) * z) / 2 - minY * z,
        });
    }, [commitView, openArea, rootRef, viewportRef]);

    const zoomTo = useCallback(
        (z: number) => {
            const rect = viewportRef.current?.getBoundingClientRect();
            if (rect === undefined) {
                return;
            }
            const cx = rect.left + rect.width / 2;
            const cy = rect.top + rect.height / 2;
            const before = toWorld(cx, cy);
            const next = clampZoom(z);
            commitView({ z: next, x: cx - rect.left - before.x * next, y: cy - rect.top - before.y * next });
        },
        [commitView, toWorld, viewportRef],
    );

    const canPan = useCallback(
        (eventTarget: EventTarget | null) => {
            if (!(eventTarget instanceof Element)) {
                return false;
            }

            return (
                eventTarget === viewportRef.current ||
                eventTarget.hasAttribute('data-world') ||
                eventTarget.hasAttribute('data-edges')
            );
        },
        [viewportRef],
    );
    usePanZoom({ viewportRef, viewRef, commit: commitView, canPan, onPanStart: closeMenu });

    /** A card measured itself: remember its size and move a new card out of the way of the others. */
    const reportSize = useCallback(
        (id: string, w: number, h: number) => {
            const known = sizesRef.current[id];
            if (known !== undefined && known.w === w && known.h === h) {
                return;
            }
            sizesRef.current = { ...sizesRef.current, [id]: { w, h } };
            setSizes(sizesRef.current);
            if (!settleRef.current.has(id)) {
                return;
            }
            settleRef.current.delete(id);
            const current = flowRef.current;
            const node = nodeById(id, current);
            if (node === undefined) {
                return;
            }
            const spot = freeSpot(
                { x: node.x, y: node.y, w, h },
                current.nodes.filter((other) => other.id !== id).map((other) => boxIn(sizesRef.current, other)),
            );
            if (spot !== null && (spot.x !== node.x || spot.y !== node.y)) {
                setFlow({
                    ...current,
                    nodes: current.nodes.map((n) =>
                        n.id === id ? { ...n, x: Math.round(spot.x), y: Math.round(spot.y) } : n,
                    ),
                });
            }
        },
        [setFlow],
    );
    const forgetSize = useCallback((id: string) => {
        const { [id]: _removed, ...rest } = sizesRef.current;
        sizesRef.current = rest;
        setSizes(rest);
    }, []);

    // ── Flow edits ─────────────────────────────────────────────────────
    const connect = useCallback(
        (from: string, to: string) => {
            const current = flowRef.current;
            const a = nodeById(from, current);
            if (a === undefined) {
                return;
            }
            const edges = current.edges.filter(
                (e) => !(e.from === from && e.to === to) && (multiOut(a) || e.from !== from) && e.to !== to,
            );
            setFlow({ ...current, edges: [...edges, { from, to }] });
            redraw();
        },
        [redraw, setFlow],
    );

    const removeEdge = useCallback(
        (edge: FlowEdge) => {
            if (runningRef.current !== false) {
                return;
            }
            const current = flowRef.current;
            setFlow({ ...current, edges: current.edges.filter((e) => !(e.from === edge.from && e.to === edge.to)) });
            redraw();
            toastMessage('Connection removed.');
        },
        [redraw, setFlow, toastMessage],
    );

    const addNode = useCallback(
        (type: NodeType, x: number, y: number, quiet = false): FlowNode => {
            const node: FlowNode = { id: uid(), type, x: Math.round(x), y: Math.round(y), data: defaults(type) };
            settleRef.current.add(node.id);
            const current = flowRef.current;
            setFlow({ ...current, nodes: [...current.nodes, node] });
            redraw();
            if (!quiet) {
                toastMessage(`${TYPES[type].title} added. Connect it from the dot of the step before.`);
            }

            return node;
        },
        [redraw, setFlow, toastMessage],
    );

    const removeNode = useCallback(
        (id: string) => {
            if (runningRef.current !== false) {
                return;
            }
            const current = flowRef.current;
            setFlow({
                nodes: current.nodes.filter((n) => n.id !== id),
                edges: current.edges.filter((e) => e.from !== id && e.to !== id),
            });
            setRunState((state) => {
                const { [id]: _removed, ...rest } = state;

                return rest;
            });
            redraw();
        },
        [redraw, setFlow],
    );

    const resetCanvas = useCallback(() => {
        if (runningRef.current !== false) {
            return;
        }
        setFlow(withTarget(fresh(), target));
        setRunState({});
        setResult(null);
        save('result', null);
        save('deployed', false);
        redraw();
    }, [redraw, setFlow, target]);

    const hideResult = useCallback(() => {
        setResult(null);
        save('result', null);
    }, []);

    /** A field change. Fields loaded from the one changed (rerender) start empty again. */
    const setField = useCallback(
        (id: string, field: Field, value: string) => {
            if (field.kind === 'note') {
                return;
            }
            const current = flowRef.current;
            const node = nodeById(id, current);
            if (node === undefined) {
                return;
            }
            const data = { ...node.data, [field.key]: value };
            field.after?.(data);
            if (field.rerender === true) {
                const fields = TYPES[node.type].fields;
                const position = fields.indexOf(field);
                fields.forEach((other, index) => {
                    if (
                        other.kind === 'select' &&
                        other.load !== undefined &&
                        other !== field &&
                        other.key !== field.key &&
                        index > position
                    ) {
                        delete data[other.key];
                    }
                });
            }
            setFlow({ ...current, nodes: current.nodes.map((n) => (n.id === id ? { ...n, data } : n)) });
            setInvalid((marks) => {
                const { [id]: _removed, ...rest } = marks;

                return rest;
            });
        },
        [setFlow],
    );

    /** A select with `only` took its single option: set it without the rerender rules. */
    const setFieldQuiet = useCallback(
        (id: string, key: string, value: string) => {
            const current = flowRef.current;
            setFlow({
                ...current,
                nodes: current.nodes.map((n) => (n.id === id ? { ...n, data: { ...n.data, [key]: value } } : n)),
            });
        },
        [setFlow],
    );

    /** The Start step offers a list with one new entry: forget it so it loads again. */
    const listChanged = useCallback((key: string) => invalidateList(key), []);

    const moveNode = useCallback(
        (id: string, x: number, y: number) => {
            const current = flowRef.current;
            setFlow({ ...current, nodes: current.nodes.map((n) => (n.id === id ? { ...n, x, y } : n)) });
        },
        [setFlow],
    );

    // ── The "Add the next step" menu ───────────────────────────────────
    const openNextMenu = (prev: FlowNode, cx: number, cy: number, p: Point) => {
        setMenu(null);
        const valid = (Object.keys(TYPES) as NodeType[]).filter((type) => canFollow(prev, type, null, flowRef.current));
        if (valid.length === 0) {
            toastMessage('Nothing can follow this step.', true);

            return;
        }
        const rect = rootRef.current?.querySelector('[data-stage]')?.getBoundingClientRect();
        setMenu({
            prev: prev.id,
            valid,
            p,
            left: Math.max(8, Math.min(cx - (rect?.left ?? 0), (rect?.width ?? 600) - 232)),
            top: Math.max(8, Math.min(cy - (rect?.top ?? 0), (rect?.height ?? 600) - 40 * valid.length - 48)),
        });
    };

    const pickNext = (type: NodeType) => {
        if (menu === null) {
            return;
        }
        const { prev, p } = menu;
        closeMenu();
        const node = addNode(type, p.x + 8, p.y - PORT_Y, true);
        connect(prev, node.id);
    };

    // ── Pointer drags ──────────────────────────────────────────────────
    const centre = (): Point => {
        const rect = viewportRef.current?.getBoundingClientRect();
        if (rect === undefined) {
            return { x: 0, y: 0 };
        }
        const area = openArea();
        const p = toWorld(rect.left + area.left + area.width / 2, rect.top + rect.height / 2);

        return { x: p.x - 140, y: p.y - 60 };
    };

    /** Click on a step in the list: add it after the step it most likely follows. */
    const appendToChain = (type: NodeType) => {
        const current = flowRef.current;
        const plan = planOf(current);
        // The newest step in the tree this one can follow, with room for it.
        const inTree = [
            ...(plan.start === null ? [] : [plan.start]),
            ...plan.servers,
            ...plan.lines.flatMap((line) => [line.source, ...line.settings]),
        ];
        const parent = [...inTree]
            .reverse()
            .find(
                (node) =>
                    canFollow(node, type, null, current) && (multiOut(node) || nextOf(node.id, current) === undefined),
            );
        if (parent === undefined) {
            const spot = centre();
            addNode(type, spot.x, spot.y);

            return;
        }
        const siblings = multiOut(parent)
            ? outsOf(parent.id, current)
                  .map((id) => nodeById(id, current))
                  .filter((node): node is FlowNode => node !== undefined)
            : [];
        const y = siblings.length > 0 ? Math.max(...siblings.map((node) => node.y + heightOf(node))) + 40 : parent.y;
        const node = addNode(type, parent.x + widthOf(parent) + 80, y, true);
        connect(parent.id, node.id);
    };

    /** A palette step: drag it to the canvas, or click to append it to the chain. */
    const dragFromPalette = (type: NodeType, event: React.PointerEvent<HTMLElement>) => {
        if (event.button !== 0) {
            return;
        }
        const item = event.currentTarget;
        const startX = event.clientX;
        const startY = event.clientY;
        let ghost: HTMLElement | null = null;
        const move = (e: PointerEvent) => {
            if (ghost === null && Math.hypot(e.clientX - startX, e.clientY - startY) < 5) {
                return;
            }
            if (ghost === null) {
                const clone = item.cloneNode(true);
                if (!(clone instanceof HTMLElement)) {
                    return;
                }
                ghost = clone;
                Object.assign(ghost.style, {
                    position: 'fixed',
                    zIndex: '2147483001',
                    width: `${item.offsetWidth}px`,
                    pointerEvents: 'none',
                    opacity: '0.92',
                    boxShadow: '0 8px 24px -8px rgb(0 0 0 / 0.35)',
                });
                ghost.classList.add('bg-card', 'rounded-lg', 'border');
                document.body.append(ghost);
            }
            ghost.style.left = `${e.clientX - 20}px`;
            ghost.style.top = `${e.clientY - 18}px`;
        };
        const stop = () => {
            window.removeEventListener('pointermove', move);
            window.removeEventListener('pointerup', up);
            window.removeEventListener('pointercancel', cancel);
        };
        // Touch: a sideways swipe scrolls the step strip (small screens) and cancels the pointer.
        const cancel = () => {
            stop();
            ghost?.remove();
        };
        const up = (e: PointerEvent) => {
            stop();
            if (ghost === null) {
                appendToChain(type);

                return;
            }
            ghost.remove();
            const rect = viewportRef.current?.getBoundingClientRect();
            if (
                rect === undefined ||
                e.clientX < rect.left ||
                e.clientX > rect.right ||
                e.clientY < rect.top ||
                e.clientY > rect.bottom
            ) {
                return;
            }
            if (e.target instanceof Element && e.target.closest('[data-palette]') !== null) {
                return;
            }
            const p = toWorld(e.clientX, e.clientY);
            addNode(type, p.x - 30, p.y - 16);
        };
        window.addEventListener('pointermove', move);
        window.addEventListener('pointerup', up);
        window.addEventListener('pointercancel', cancel);
    };

    /** Drag a card by its header. Pointer capture keeps the drag even when the pointer outruns the card. */
    const dragNode = (node: FlowNode, event: React.PointerEvent<HTMLElement>) => {
        if (
            event.button !== 0 ||
            (event.target instanceof Element && event.target.closest('button, input, select, textarea') !== null)
        ) {
            return;
        }
        const handle = event.currentTarget;
        event.stopPropagation();
        event.preventDefault();
        closeMenu();
        try {
            handle.setPointerCapture(event.pointerId);
        } catch {
            // Not capturable.
        }
        const ox = event.clientX / viewRef.current.z - node.x;
        const oy = event.clientY / viewRef.current.z - node.y;
        // The other cards stay put during the drag, so measure them once.
        const others = flowRef.current.nodes.filter((m) => m.id !== node.id).map(boxOf);
        const w = widthOf(node);
        const h = heightOf(node);
        const move = (e: PointerEvent) => {
            if (e.pointerId !== event.pointerId) {
                return;
            }
            // Cards cannot cover each other: stop at the edge of a card in the way.
            const spot = freeSpot(
                { x: e.clientX / viewRef.current.z - ox, y: e.clientY / viewRef.current.z - oy, w, h },
                others,
            );
            if (spot !== null) {
                moveNode(node.id, Math.round(spot.x), Math.round(spot.y));
            }
        };
        const up = (e: PointerEvent) => {
            if (e.pointerId !== event.pointerId) {
                return;
            }
            window.removeEventListener('pointermove', move);
            window.removeEventListener('pointerup', up);
            window.removeEventListener('pointercancel', up);
        };
        window.addEventListener('pointermove', move);
        window.addEventListener('pointerup', up);
        window.addEventListener('pointercancel', up);
    };

    /** Drag from an output port: drop on a card to connect, on empty space to pick the next step. */
    const startConnect = (node: FlowNode, event: React.PointerEvent<HTMLElement>) => {
        event.stopPropagation();
        event.preventDefault();
        if (runningRef.current !== false) {
            return;
        }
        setArmed(node.id);
        const current = nodeById(node.id, flowRef.current) ?? node;
        const a: Point = { x: current.x + widthOf(current), y: current.y + PORT_Y };
        let candidate: FlowNode | null = null;
        const move = (e: PointerEvent) => {
            setTemp({ a, b: toWorld(e.clientX, e.clientY) });
            const hit = document.elementFromPoint(e.clientX, e.clientY)?.closest<HTMLElement>('[data-node-id]');
            const id = hit?.dataset.nodeId;
            const found = id !== undefined && id !== node.id ? nodeById(id, flowRef.current) : undefined;
            candidate = found !== undefined && canFollow(node, found.type, found, flowRef.current) ? found : null;
            setDropTarget(candidate?.id ?? null);
        };
        const up = (e: PointerEvent) => {
            window.removeEventListener('pointermove', move);
            window.removeEventListener('pointerup', up);
            setArmed(null);
            setTemp(null);
            setDropTarget(null);
            if (candidate !== null) {
                connect(node.id, candidate.id);

                return;
            }
            const over = document.elementFromPoint(e.clientX, e.clientY);
            if (over?.closest('[data-node-id]') !== null && over !== null) {
                toastMessage('That step cannot follow this one.', true);

                return;
            }
            const p = toWorld(e.clientX, e.clientY);
            if (Math.hypot(p.x - a.x, p.y - a.y) < 12) {
                return;
            }
            setPendingLine({ a, b: p });
            openNextMenu(node, e.clientX, e.clientY, p);
        };
        window.addEventListener('pointermove', move);
        window.addEventListener('pointerup', up);
    };

    // ── Run ────────────────────────────────────────────────────────────
    const runFlow = async (action: RunAction): Promise<void> => {
        if (runningRef.current !== false) {
            return;
        }
        closeMenu();
        const plan = planOf(flowRef.current);
        const { problems, invalid: marks } = validatePlan(plan);
        if (problems.length > 0) {
            setInvalid(Object.fromEntries(marks.map((id) => [id, true as const])));
            toastMessage(problems[0] ?? 'Fix the steps first.', true);

            return;
        }
        runningRef.current = action;
        setRunning(action);
        setRunState({});
        setResult(null);
        save('result', null);
        save('deployed', false);
        const servers = [...new Set(plan.lines.map((line) => line.server))];
        const list = [
            ...(plan.start === null ? [] : [plan.start]),
            ...servers,
            ...plan.lines.flatMap((line) => [line.source, ...line.settings]),
            ...(plan.deploy === null ? [] : [plan.deploy]),
        ];
        const names = uniqueLabels(plan.lines.map((line) => line.source));
        setRun({
            ...emptyRun(),
            open: true,
            title: action === 'save' ? 'Saving' : 'Deploying',
            sub: `${plan.lines.length} resource${plan.lines.length === 1 ? '' : 's'}`,
            panes: [{ key: 'all', label: 'Steps', href: '', state: '', status: '', lines: [] }],
            active: 'all',
            steps: list.map((node) => ({
                id: node.id,
                label: names.get(node.id) ?? TYPES[node.type].title,
                state: '',
                message: 'Waiting',
            })),
        });
        setInvalid({});

        // The page can be left (and the canvas mounted again) during a run.
        const owner = mountRef.current;
        const live = () => mountRef.current === owner;
        const patchPane = (key: string, patch: Partial<Pane>) =>
            setRun((prev) => ({
                ...prev,
                panes: prev.panes.map((pane) => (pane.key === key ? { ...pane, ...patch } : pane)),
            }));
        const host: RunHost = {
            live,
            step: (id, state, message) => {
                setRunState((prev) => ({ ...prev, [id]: { state, message } }));
                setInvalid((prev) => {
                    const { [id]: _removed, ...rest } = prev;

                    return rest;
                });
                setRun((prev) => ({
                    ...prev,
                    steps: prev.steps.map((step) => (step.id === id ? { ...step, state, message } : step)),
                }));
            },
            log: (message, cls, paneKey) =>
                setRun((prev) => {
                    const key = prev.panes.some((pane) => pane.key === paneKey) ? paneKey : 'all';

                    return {
                        ...prev,
                        panes: prev.panes.map((pane) =>
                            pane.key === key ? { ...pane, lines: [...pane.lines, { text: message, cls }] } : pane,
                        ),
                    };
                }),
            openPane: (key, label, href = '') =>
                setRun((prev) =>
                    prev.panes.some((pane) => pane.key === key)
                        ? prev
                        : { ...prev, panes: [...prev.panes, { key, label, href, state: '', status: '', lines: [] }] },
                ),
            paneState: (key, state, status) => patchPane(key, { state, status }),
            paneHref: (key, href) =>
                setRun((prev) =>
                    withOpenHref({
                        ...prev,
                        panes: prev.panes.map((pane) => (pane.key === key ? { ...pane, href } : pane)),
                    }),
                ),
            showPane: (key) => setRun((prev) => withOpenHref({ ...prev, active: key })),
            summary: (patch) => setRun((prev) => withOpenHref({ ...prev, ...patch })),
        };

        const outcome = await runPlan(plan, action, host);
        if (!live()) {
            return;
        }
        if (outcome.ok && plan.deploy !== null) {
            const next: Result = { after: plan.deploy.id, urls: outcome.urls, href: outcome.href };
            setResult(next);
            save('result', next);
            // The next visit starts with an empty canvas.
            if (action === 'deploy') {
                save('deployed', true);
            }
        }
        runningRef.current = false;
        setRunning(false);
    };

    return {
        target,
        canAdd,
        flow,
        view,
        sizes,
        runState,
        invalid,
        result,
        running,
        menu,
        pendingLine,
        temp,
        armed,
        dropTarget,
        toast,
        run,
        setRun,
        reportSize,
        forgetSize,
        addNode,
        removeNode,
        connect,
        removeEdge,
        setField,
        setFieldQuiet,
        listChanged,
        resetCanvas,
        hideResult,
        closeMenu,
        pickNext,
        dragFromPalette,
        dragNode,
        startConnect,
        runFlow,
        fit,
        zoomTo,
        toastMessage,
    };
}
