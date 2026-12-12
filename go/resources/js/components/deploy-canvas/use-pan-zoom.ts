import { useEffect, type RefObject } from 'react';

import { clampZoom, type View } from './geometry';

interface PanZoomOptions {
    viewportRef: RefObject<HTMLDivElement | null>;
    viewRef: RefObject<View>;
    commit: (view: View) => void;
    /** Which left-button presses start a pan. */
    canPan: (target: EventTarget | null) => boolean;
    onPanStart: () => void;
}

/**
 * Wheel zoom (ctrl or cmd) and pan, drag to pan on the background, middle
 * button drag to pan anywhere, and two-finger pinch on touch screens.
 */
export function usePanZoom({ viewportRef, viewRef, commit, canPan, onPanStart }: PanZoomOptions): void {
    useEffect(() => {
        const viewport = viewportRef.current;
        if (viewport === null) {
            return;
        }

        const toWorld = (cx: number, cy: number) => {
            const view = viewRef.current;
            const rect = viewport.getBoundingClientRect();

            return { x: (cx - rect.left - view.x) / view.z, y: (cy - rect.top - view.y) / view.z };
        };
        const zoomAt = (z: number, cx: number, cy: number) => {
            const rect = viewport.getBoundingClientRect();
            const before = toWorld(cx, cy);
            const next = clampZoom(z);
            commit({ z: next, x: cx - rect.left - before.x * next, y: cy - rect.top - before.y * next });
        };

        const onWheel = (event: WheelEvent) => {
            event.preventDefault();
            const view = viewRef.current;
            if (event.ctrlKey || event.metaKey) {
                zoomAt(view.z * Math.exp(-event.deltaY * 0.01), event.clientX, event.clientY);
            } else {
                commit({ ...view, x: view.x - event.deltaX, y: view.y - event.deltaY });
            }
        };

        // Touch: two fingers pinch to zoom and pan, anywhere on the viewport (also on cards).
        const touches = new Map<number, { x: number; y: number }>();
        const pinchFingers = new Set<number>();
        let pinch: { cx: number; cy: number; d: number; z: number; x: number; y: number } | null = null;
        const pinchState = () => {
            const [a, b] = [...touches.values()];
            if (a === undefined || b === undefined) {
                return null;
            }

            return { cx: (a.x + b.x) / 2, cy: (a.y + b.y) / 2, d: Math.max(1, Math.hypot(a.x - b.x, a.y - b.y)) };
        };
        const onTouchDown = (event: PointerEvent) => {
            if (event.pointerType !== 'touch') {
                return;
            }
            touches.set(event.pointerId, { x: event.clientX, y: event.clientY });
            if (touches.size !== 2) {
                return;
            }
            for (const id of touches.keys()) {
                pinchFingers.add(id);
            }
            const start = pinchState();
            if (start === null) {
                return;
            }
            pinch = { ...start, z: viewRef.current.z, ...toWorld(start.cx, start.cy) };
            onPanStart();
            event.stopImmediatePropagation();
        };
        const onTouchMove = (event: PointerEvent) => {
            if (!touches.has(event.pointerId)) {
                return;
            }
            touches.set(event.pointerId, { x: event.clientX, y: event.clientY });
            if (!pinchFingers.has(event.pointerId)) {
                return;
            }
            // Pinch fingers stay out of card drags and one-finger pans until they lift.
            event.stopImmediatePropagation();
            if (pinch === null || touches.size < 2) {
                return;
            }
            const now = pinchState();
            if (now === null) {
                return;
            }
            const rect = viewport.getBoundingClientRect();
            const z = clampZoom((pinch.z * now.d) / pinch.d);
            commit({ z, x: now.cx - rect.left - pinch.x * z, y: now.cy - rect.top - pinch.y * z });
        };
        const liftFinger = (event: PointerEvent) => {
            touches.delete(event.pointerId);
            pinchFingers.delete(event.pointerId);
            if (touches.size < 2) {
                pinch = null;
            }
        };

        // A middle-button pan that moved does not also open the link under the pointer in a new tab.
        let panned = false;
        const onAuxClick = (event: MouseEvent) => {
            if (!panned) {
                return;
            }
            panned = false;
            event.preventDefault();
            event.stopPropagation();
        };

        const startPan = (event: PointerEvent, middle: boolean) => {
            onPanStart();
            const origin = { cx: event.clientX, cy: event.clientY, view: viewRef.current };
            let moved = false;
            try {
                viewport.setPointerCapture(event.pointerId);
            } catch {
                // A synthetic or already released pointer.
            }
            viewport.dataset.panning = 'true';
            const move = (moveEvent: PointerEvent) => {
                if (!moved && Math.hypot(moveEvent.clientX - origin.cx, moveEvent.clientY - origin.cy) < 4) {
                    return;
                }
                moved = true;
                commit({
                    ...origin.view,
                    x: origin.view.x + moveEvent.clientX - origin.cx,
                    y: origin.view.y + moveEvent.clientY - origin.cy,
                });
            };
            const up = () => {
                delete viewport.dataset.panning;
                viewport.removeEventListener('pointermove', move);
                viewport.removeEventListener('pointerup', up);
                viewport.removeEventListener('pointercancel', up);
                if (middle) {
                    panned = moved;
                }
            };
            viewport.addEventListener('pointermove', move);
            viewport.addEventListener('pointerup', up);
            viewport.addEventListener('pointercancel', up);
        };
        // The middle mouse button pans from anywhere. Capture phase: the press does not reach the card drags.
        const onMiddleDown = (event: PointerEvent) => {
            panned = false;
            if (pinch !== null || event.pointerType !== 'mouse' || event.button !== 1) {
                return;
            }
            event.preventDefault();
            event.stopPropagation();
            startPan(event, true);
        };
        const onLeftDown = (event: PointerEvent) => {
            if (event.button !== 0 || pinch !== null || !canPan(event.target)) {
                return;
            }
            startPan(event, false);
        };
        const onDragStart = (event: Event) => event.preventDefault();

        viewport.addEventListener('wheel', onWheel, { passive: false });
        viewport.addEventListener('pointerdown', onTouchDown, true);
        viewport.addEventListener('pointermove', onTouchMove, true);
        viewport.addEventListener('pointerup', liftFinger, true);
        viewport.addEventListener('pointercancel', liftFinger, true);
        viewport.addEventListener('dragstart', onDragStart);
        viewport.addEventListener('auxclick', onAuxClick, true);
        viewport.addEventListener('pointerdown', onMiddleDown, true);
        viewport.addEventListener('pointerdown', onLeftDown);

        return () => {
            viewport.removeEventListener('wheel', onWheel);
            viewport.removeEventListener('pointerdown', onTouchDown, true);
            viewport.removeEventListener('pointermove', onTouchMove, true);
            viewport.removeEventListener('pointerup', liftFinger, true);
            viewport.removeEventListener('pointercancel', liftFinger, true);
            viewport.removeEventListener('dragstart', onDragStart);
            viewport.removeEventListener('auxclick', onAuxClick, true);
            viewport.removeEventListener('pointerdown', onMiddleDown, true);
            viewport.removeEventListener('pointerdown', onLeftDown);
        };
    }, [viewportRef, viewRef, commit, canPan, onPanStart]);
}
