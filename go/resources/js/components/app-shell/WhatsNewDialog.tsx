import { router } from '@inertiajs/react';
import { useEffect, useState } from 'react';

import { Button } from '@/components/ui/button';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { Skeleton } from '@/components/ui/skeleton';

import type { ChangelogEntry, ChangelogResponse } from './types';

interface WhatsNewDialogProps {
    open: boolean;
    onOpenChange: (open: boolean) => void;
}

/** The What's New dialog of App\Livewire\SettingsDropdown. */
export function WhatsNewDialog({ open, onOpenChange }: WhatsNewDialogProps) {
    const [entries, setEntries] = useState<ChangelogEntry[] | null>(null);
    const [unread, setUnread] = useState(0);

    useEffect(() => {
        if (!open) {
            return;
        }
        let cancelled = false;
        void fetch('/whats-new', { headers: { Accept: 'application/json' } })
            .then(async (response) => (response.ok ? ((await response.json()) as ChangelogResponse) : null))
            .then((data) => {
                if (cancelled || data === null) {
                    return;
                }
                setEntries(data.entries);
                setUnread(data.unread);
            })
            .catch(() => {
                if (!cancelled) {
                    setEntries([]);
                }
            });

        return () => {
            cancelled = true;
        };
    }, [open]);

    const markAllRead = () => {
        router.post(
            '/whats-new/read',
            {},
            {
                preserveScroll: true,
                onSuccess: () => {
                    setEntries((current) => current?.map((entry) => ({ ...entry, is_read: true })) ?? null);
                    setUnread(0);
                    router.reload({ only: ['shell'] });
                },
            },
        );
    };

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-w-2xl">
                <DialogHeader>
                    <DialogTitle>What&apos;s New</DialogTitle>
                    <DialogDescription>Product news since the last release you read.</DialogDescription>
                </DialogHeader>

                <div className="flex max-h-[60vh] flex-col gap-3 overflow-y-auto">
                    {entries === null ? (
                        <Skeleton className="h-24 w-full" />
                    ) : entries.length === 0 ? (
                        <p className="text-muted-foreground text-sm">There is nothing new right now.</p>
                    ) : (
                        entries.map((entry) => (
                            <article key={entry.tag_name} className="rounded-lg border p-3">
                                <header className="flex items-baseline justify-between gap-2">
                                    <h3 className="text-sm font-semibold">{entry.title || entry.tag_name}</h3>
                                    <span className="text-muted-foreground text-[11px]">
                                        {new Date(entry.published_at).toLocaleDateString()}
                                    </span>
                                </header>
                                {entry.content_html ? (
                                    <div
                                        className="text-muted-foreground mt-1 text-[13px] [&_a]:underline [&_li]:ml-4 [&_li]:list-disc"
                                        dangerouslySetInnerHTML={{ __html: entry.content_html }}
                                    />
                                ) : null}
                            </article>
                        ))
                    )}
                </div>

                <DialogFooter>
                    <Button variant="outline" onClick={markAllRead} disabled={unread === 0}>
                        Mark all as read
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
