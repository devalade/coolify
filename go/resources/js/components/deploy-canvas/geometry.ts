export const MIN_ZOOM = 0.25;
export const MAX_ZOOM = 2;

/** Space that cards keep between them. */
export const BOX_GAP = 16;

export interface Box {
    x: number;
    y: number;
    w: number;
    h: number;
}

/** True when boxes a and b are at least gap apart. */
export function apart(a: Box, b: Box, gap = BOX_GAP): boolean {
    return a.x >= b.x + b.w + gap || a.x + a.w + gap <= b.x || a.y >= b.y + b.h + gap || a.y + a.h + gap <= b.y;
}

/**
 * The free spot nearest to box that keeps gap clear of every box in others: the
 * box itself, or it pushed against an edge (or a corner) of the boxes in the
 * way. Null when no such spot is found.
 */
export function freeSpot(box: Box, others: Box[], gap = BOX_GAP): Box | null {
    const free = (candidate: Box) => others.every((other) => apart(candidate, other, gap));
    if (free(box)) {
        return box;
    }
    const xs = [box.x, ...others.flatMap((o) => [o.x - box.w - gap, o.x + o.w + gap])];
    const ys = [box.y, ...others.flatMap((o) => [o.y - box.h - gap, o.y + o.h + gap])];
    let best: Box | null = null;
    let bestDistance = Infinity;
    for (const x of xs) {
        for (const y of ys) {
            const distance = Math.hypot(x - box.x, y - box.y);
            if (distance < bestDistance && free({ ...box, x, y })) {
                best = { ...box, x, y };
                bestDistance = distance;
            }
        }
    }

    return best;
}

export interface View {
    x: number;
    y: number;
    z: number;
}

export function clampZoom(z: number): number {
    return Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, z));
}
