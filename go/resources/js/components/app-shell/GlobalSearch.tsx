import { router } from '@inertiajs/react';
import { FolderKanban, LayoutDashboard, Search, Server as ServerIcon, Users } from 'lucide-react';
import { useEffect, useState, type KeyboardEvent } from 'react';

import { Dialog, DialogContent, DialogDescription, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { cn } from '@/lib/utils';

import type { SearchResult } from './types';

interface GlobalSearchProps {
    open: boolean;
    onOpenChange: (open: boolean) => void;
}

const suggested: SearchResult[] = [
    { label: 'Dashboard', description: 'Page', href: '/', type: 'page' },
    { label: 'Projects', description: 'Page', href: '/projects', type: 'page' },
    { label: 'Servers', description: 'Page', href: '/servers', type: 'page' },
    { label: 'Team', description: 'Page', href: '/team', type: 'page' },
];

const icons: Record<string, typeof Search> = {
    page: LayoutDashboard,
    project: FolderKanban,
    server: ServerIcon,
    team: Users,
};

/** The command palette of App\Livewire\GlobalSearch. */
export function GlobalSearch({ open, onOpenChange }: GlobalSearchProps) {
    const [query, setQuery] = useState('');
    const [results, setResults] = useState<SearchResult[]>([]);
    const [active, setActive] = useState(0);

    useEffect(() => {
        if (!open) {
            setQuery('');
            setResults([]);
            setActive(0);
        }
    }, [open]);

    useEffect(() => {
        const trimmed = query.trim();
        if (!open || trimmed === '') {
            setResults([]);
            setActive(0);

            return;
        }
        let cancelled = false;
        const timer = window.setTimeout(() => {
            void fetch(`/search?q=${encodeURIComponent(trimmed)}`, { headers: { Accept: 'application/json' } })
                .then(async (response) => (response.ok ? ((await response.json()) as SearchResult[]) : []))
                .then((items) => {
                    if (cancelled) {
                        return;
                    }
                    setResults(items);
                    setActive(0);
                })
                .catch(() => {
                    if (!cancelled) {
                        setResults([]);
                    }
                });
        }, 150);

        return () => {
            cancelled = true;
            window.clearTimeout(timer);
        };
    }, [open, query]);

    const items = query.trim() === '' ? suggested : results;

    const choose = (item: SearchResult | undefined) => {
        if (!item) {
            return;
        }
        onOpenChange(false);
        router.visit(item.href);
    };

    const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
        if (event.key === 'ArrowDown') {
            event.preventDefault();
            setActive((index) => (items.length === 0 ? 0 : (index + 1) % items.length));
        }
        if (event.key === 'ArrowUp') {
            event.preventDefault();
            setActive((index) => (items.length === 0 ? 0 : (index - 1 + items.length) % items.length));
        }
        if (event.key === 'Enter') {
            event.preventDefault();
            choose(items[active]);
        }
    };

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-w-xl gap-0 p-0 sm:max-w-xl">
                <DialogTitle className="sr-only">Search</DialogTitle>
                <DialogDescription className="sr-only">Search the pages and resources of this team.</DialogDescription>
                <div className="flex items-center gap-2 border-b px-3">
                    <Search aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
                    <Input
                        value={query}
                        onChange={(event) => setQuery(event.target.value)}
                        onKeyDown={onKeyDown}
                        placeholder="Search projects, servers and pages"
                        aria-label="Search"
                        className="h-11 border-0 bg-transparent px-0 shadow-none focus-visible:ring-0"
                        autoFocus
                    />
                </div>
                <div className="max-h-80 overflow-y-auto p-1">
                    {items.length === 0 ? (
                        <p className="text-muted-foreground px-3 py-6 text-center text-sm">No results.</p>
                    ) : (
                        items.map((item, index) => {
                            const Icon = icons[item.type] ?? Search;

                            return (
                                <button
                                    key={`${item.type}-${item.href}`}
                                    type="button"
                                    onMouseEnter={() => setActive(index)}
                                    onClick={() => choose(item)}
                                    className={cn(
                                        'flex w-full items-center gap-2 rounded-md px-2 py-2 text-left text-[13px]',
                                        index === active && 'bg-accent',
                                    )}
                                >
                                    <Icon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
                                    <span className="min-w-0 flex-1 truncate">{item.label}</span>
                                    <span className="text-muted-foreground shrink-0 text-[11px]">
                                        {item.description}
                                    </span>
                                </button>
                            );
                        })
                    )}
                </div>
                <p className="text-muted-foreground border-t px-3 py-2 text-[11px]">
                    Enter opens the first result. Escape closes.
                </p>
            </DialogContent>
        </Dialog>
    );
}
