import { Link, router } from '@inertiajs/react';
import { ChevronDown } from 'lucide-react';
import { useState } from 'react';

import { Badge } from '@/components/ui/badge';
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

import { U24SeverityBadge } from './U24Badges';
import type { U24Button, U24Card, U24CardAction, U24CardRow } from './u24-security-types';

const BADGE: Record<string, string> = {
    error: 'border-error/40 bg-error/10 text-error',
    warning: 'border-warning/40 bg-warning/10 text-warning',
    neutral: 'border-border bg-muted text-foreground',
};

/** Where a button posts, from the call the card builds for it. */
function target(base: string, button: U24Button): { url: string; data: Record<string, string> } {
    const root = `${base}/vulnerabilities`;
    switch (button.call.name) {
        case 'updateImage':
            return {
                url: `${root}/update`,
                data: { ref: button.call.args[0] ?? '', owner: button.call.args[1] ?? '' },
            };
        case 'updateImages':
            return { url: `${root}/update-images`, data: { key: button.call.args[0] ?? '' } };
        default:
            return { url: `${root}/rebuild`, data: {} };
    }
}

function ActionButton({ base, action, primary }: { base: string; action: U24CardAction; primary: boolean }) {
    const [open, setOpen] = useState(false);
    const [busy, setBusy] = useState(false);
    const button = action.button;

    const confirm = () => {
        if (button === null) {
            return;
        }
        const { url, data } = target(base, button);
        setBusy(true);
        router.post(url, data, {
            preserveScroll: true,
            onFinish: () => {
                setBusy(false);
                setOpen(false);
            },
        });
    };

    return (
        <div className="flex flex-col gap-2">
            {!primary ? <p className="text-[13px]">{action.sentence}</p> : null}
            <div className="flex flex-wrap items-center gap-2">
                {button !== null ? (
                    <Button size="sm" variant={primary ? 'default' : 'outline'} onClick={() => setOpen(true)}>
                        {button.label}
                    </Button>
                ) : null}
                {action.copy !== null ? (
                    <Button
                        size="sm"
                        variant="outline"
                        onClick={() => void navigator.clipboard.writeText(action.copy ?? '')}
                    >
                        Copy <code className="font-mono">{action.copy}</code>
                    </Button>
                ) : null}
            </div>
            {button !== null ? (
                <Dialog open={open} onOpenChange={setOpen}>
                    <DialogContent>
                        <DialogHeader>
                            <DialogTitle>{button.title}</DialogTitle>
                            <DialogDescription>{button.warning}</DialogDescription>
                        </DialogHeader>
                        <ul className="list-disc space-y-1 pl-5 text-[13px]">
                            {button.actions.map((line) => (
                                <li key={line}>{line}</li>
                            ))}
                        </ul>
                        <DialogFooter>
                            <Button variant="outline" onClick={() => setOpen(false)}>
                                Cancel
                            </Button>
                            <Button disabled={busy} onClick={confirm}>
                                {button.label}
                            </Button>
                        </DialogFooter>
                    </DialogContent>
                </Dialog>
            ) : null}
        </div>
    );
}

function CardRow({
    row,
    single,
    base,
    canUpdate,
    onShowFindings,
}: {
    row: U24CardRow;
    single: boolean;
    base: string;
    canUpdate: boolean;
    onShowFindings: (image: string | null) => void;
}) {
    const [open, setOpen] = useState(row.open);
    const title = row.name ?? row.ref;

    return (
        <div className="px-4 py-3">
            {!single ? (
                <button
                    type="button"
                    className="flex w-full items-center justify-between gap-3 text-left"
                    aria-expanded={open}
                    onClick={() => setOpen(!open)}
                >
                    <span className="flex min-w-0 items-center gap-2">
                        <ChevronDown
                            aria-hidden="true"
                            className={cn('size-3.5 shrink-0 transition-transform', !open && '-rotate-90')}
                        />
                        <span className="truncate text-[13px] font-medium">{title}</span>
                        {row.name !== null ? (
                            <span className="text-muted-foreground truncate font-mono text-[11px]">{row.ref}</span>
                        ) : null}
                    </span>
                    {row.badge !== null ? (
                        <Badge variant="outline" className={BADGE[row.badgeType] ?? BADGE.neutral}>
                            {row.badge}
                        </Badge>
                    ) : null}
                </button>
            ) : null}
            {open || single ? (
                <div className={cn('flex flex-col gap-4', !single && 'mt-3 pl-5')}>
                    <div className="flex max-w-3xl flex-col gap-3">
                        <p className="text-[15px] leading-6 font-medium text-pretty">{row.sentence}</p>
                        {row.primary !== null && row.status !== 'check_needed' ? (
                            <ActionButton base={base} action={row.primary} primary />
                        ) : null}
                        {row.mergedWith !== null ? (
                            <p className="text-muted-foreground text-[12px]">Updated together with {row.mergedWith}.</p>
                        ) : null}
                        {[row.attackNote, row.advice, ...row.lines].map((line) =>
                            line === null ? null : (
                                <p key={line} className="text-muted-foreground text-[13px] leading-5">
                                    {line}
                                </p>
                            ),
                        )}
                        {row.versionNotes.map((note) => (
                            <p key={note.text} className="text-muted-foreground text-[13px] leading-5">
                                {note.text}{' '}
                                {note.link !== null ? (
                                    <Link href={note.link} className="underline underline-offset-4">
                                        Registry logins
                                    </Link>
                                ) : null}
                            </p>
                        ))}
                    </div>
                    {row.override !== null ? (
                        <p className="text-muted-foreground max-w-3xl text-[12px] leading-5">
                            Coolify deploys <code className="font-mono">{row.override.to}</code> instead of{' '}
                            <code className="font-mono">{row.override.from}</code> from your compose file.{' '}
                            {canUpdate ? (
                                <button
                                    type="button"
                                    className="text-foreground underline underline-offset-4"
                                    title="The next deploy uses the image of the compose file again."
                                    onClick={() =>
                                        router.post(
                                            `${base}/vulnerabilities/override/remove`,
                                            { service: row.override?.service ?? '' },
                                            { preserveScroll: true },
                                        )
                                    }
                                >
                                    Use the compose file
                                </button>
                            ) : null}
                        </p>
                    ) : null}
                    {row.why.length > 0 ? (
                        <div className="flex flex-col gap-2">
                            <h4 className="text-[12px] font-medium">
                                {row.status === 'no_fix' ? 'Not fixed yet' : 'Fixed by this update'}
                            </h4>
                            <ul className="divide-y overflow-hidden rounded-lg border">
                                {row.why.map((entry) => (
                                    <li
                                        key={`${entry.display_id}-${entry.title}`}
                                        className="flex flex-col gap-1 px-3 py-2.5"
                                    >
                                        <div className="flex flex-wrap items-start justify-between gap-2">
                                            <span className="text-[13px] leading-5">{entry.title}</span>
                                            <span
                                                className="flex shrink-0 items-center gap-1.5"
                                                title={entry.cvssNote ?? undefined}
                                            >
                                                <U24SeverityBadge severity={entry.severity} />
                                                {entry.cvss !== null ? (
                                                    <span className="text-muted-foreground text-[12px] tabular-nums">
                                                        {entry.cvss}
                                                    </span>
                                                ) : null}
                                            </span>
                                        </div>
                                        <div className="text-muted-foreground flex flex-wrap items-center gap-x-1.5 text-[11px]">
                                            {entry.package !== '' ? (
                                                <span className="font-mono break-all">
                                                    {`${entry.package} ${entry.version}`.trim()} ·
                                                </span>
                                            ) : null}
                                            {entry.link !== null ? (
                                                <a
                                                    href={entry.link}
                                                    target="_blank"
                                                    rel="noopener noreferrer"
                                                    className="font-mono underline underline-offset-4"
                                                >
                                                    {entry.display_id}
                                                </a>
                                            ) : (
                                                <span className="font-mono">{entry.display_id}</span>
                                            )}
                                            {entry.signal !== null ? (
                                                <span className={cn(entry.exploited && 'text-error')}>
                                                    · {entry.signal}
                                                </span>
                                            ) : null}
                                        </div>
                                    </li>
                                ))}
                            </ul>
                            {row.whyMore > 0 ? (
                                <div>
                                    <button
                                        type="button"
                                        className="text-[12px] underline underline-offset-4"
                                        onClick={() => onShowFindings(row.filter)}
                                    >
                                        {row.whyMore.toLocaleString()} more {row.whyMore === 1 ? 'problem' : 'problems'}{' '}
                                        this update fixes
                                    </button>
                                </div>
                            ) : null}
                        </div>
                    ) : null}
                    {row.provenance !== null ? (
                        <p className="text-muted-foreground max-w-3xl text-[12px] leading-5">
                            <span className="text-foreground font-medium">How Coolify knows:</span> {row.provenance}
                        </p>
                    ) : null}
                    {row.others.length > 0 ? (
                        <details className="group">
                            <summary className="text-muted-foreground cursor-pointer text-[12px] font-medium">
                                {row.others.length + row.moreActions} other{' '}
                                {row.others.length + row.moreActions === 1 ? 'fix' : 'fixes'}
                            </summary>
                            <div className="mt-2 flex flex-col divide-y rounded-lg border">
                                {row.others.map((other) => (
                                    <div key={other.key} className="px-3 py-2.5">
                                        <ActionButton base={base} action={other} primary={false} />
                                    </div>
                                ))}
                            </div>
                            {row.moreActions > 0 ? (
                                <p className="text-muted-foreground mt-2 text-[12px]">and {row.moreActions} more</p>
                            ) : null}
                        </details>
                    ) : null}
                </div>
            ) : null}
        </div>
    );
}

/** The main card of the Security page: the status of each image and the action that fixes the most. */
export default function U24SecurityCard({
    card,
    base,
    canUpdate,
    onShowFindings,
}: {
    card: U24Card;
    base: string;
    canUpdate: boolean;
    onShowFindings: (image: string | null) => void;
}) {
    return (
        <section className="bg-card rounded-xl border">
            <header className="flex flex-wrap items-center justify-between gap-2 border-b px-4 py-3">
                <h2 className="text-sm font-medium">{card.header ?? 'Security'}</h2>
                {card.badge !== null ? (
                    <Badge variant="outline" className={BADGE[card.badgeType] ?? BADGE.neutral}>
                        {card.badge}
                    </Badge>
                ) : null}
            </header>
            <div className="divide-y">
                {card.rows.map((row) => (
                    <CardRow
                        key={row.key}
                        row={row}
                        single={card.single}
                        base={base}
                        canUpdate={canUpdate}
                        onShowFindings={onShowFindings}
                    />
                ))}
            </div>
        </section>
    );
}
