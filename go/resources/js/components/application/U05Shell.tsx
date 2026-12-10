import type { ReactNode } from 'react';

import { cn } from '@/lib/utils';

// Every application screen uses the one ApplicationShell frame.
export { default } from './ApplicationShell';

/** The status dot and label of an application or a deployment. */
export function StatusDot({ status, type }: { status: string; type: string }) {
    return (
        <span className="bg-card text-muted-foreground inline-flex shrink-0 items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px] font-medium">
            <span
                aria-hidden="true"
                className={cn(
                    'size-1.5 shrink-0 rounded-full',
                    type === 'success' && 'bg-success',
                    type === 'warning' && 'bg-warning',
                    type === 'error' && 'bg-error',
                    type === 'neutral' && 'bg-muted-foreground',
                )}
            />
            {status}
        </span>
    );
}

/** The layer card of DESIGN.md: a title row and an inset well. */
export function U05Section({
    title,
    description,
    actions,
    children,
}: {
    title: string;
    description?: string;
    actions?: ReactNode;
    children: ReactNode;
}) {
    return (
        <section className="bg-card flex flex-col gap-2 rounded-xl border p-1.5 shadow-sm">
            <div className="flex flex-wrap items-start justify-between gap-3 px-2 py-1">
                <div className="min-w-0">
                    <h2 className="text-[13px] leading-5 font-semibold">{title}</h2>
                    {description ? (
                        <p className="text-muted-foreground mt-0.5 text-[11px] leading-4">{description}</p>
                    ) : null}
                </div>
                {actions ? <div className="flex items-center gap-2">{actions}</div> : null}
            </div>
            <div className="bg-background rounded-lg border p-4 shadow-sm">{children}</div>
        </section>
    );
}

/** The same card without the inset padding, for a table. */
export function U05FlushSection({
    title,
    description,
    actions,
    children,
}: {
    title: string;
    description?: string;
    actions?: ReactNode;
    children: ReactNode;
}) {
    return (
        <section className="bg-card flex flex-col gap-2 rounded-xl border p-1.5 shadow-sm">
            <div className="flex flex-wrap items-start justify-between gap-3 px-2 py-1">
                <div className="min-w-0">
                    <h2 className="text-[13px] leading-5 font-semibold">{title}</h2>
                    {description ? (
                        <p className="text-muted-foreground mt-0.5 text-[11px] leading-4">{description}</p>
                    ) : null}
                </div>
                {actions ? <div className="flex items-center gap-2">{actions}</div> : null}
            </div>
            <div className="bg-background overflow-hidden rounded-lg border shadow-sm">{children}</div>
        </section>
    );
}

export function U05Empty({ title, description }: { title: string; description: string }) {
    return (
        <div className="flex flex-col items-center gap-1 px-4 py-10 text-center">
            <p className="text-[13px] font-medium">{title}</p>
            <p className="text-muted-foreground max-w-sm text-[11px]">{description}</p>
        </div>
    );
}
