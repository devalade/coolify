import { Link, router, useForm } from '@inertiajs/react';
import { LayoutGrid, List, Network, Plus, Search, Tag as TagIcon } from 'lucide-react';
import { useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { SelectField } from '@/components/settings/fields';
import { buttonVariants, Button } from '@/components/ui/button';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { cn } from '@/lib/utils';

export interface TagRow {
    id: number;
    name: string;
    href: string;
    applicationsCount: number;
    servicesCount: number;
    resourceCount: number;
}

interface Props {
    shell: Shell;
    tags: TagRow[];
    view: 'grid' | 'table';
    canCreate: boolean;
}

const SORTS = [
    { value: 'name-asc', label: 'Name A-Z' },
    { value: 'name-desc', label: 'Name Z-A' },
    { value: 'resources-desc', label: 'Most resources' },
];

function resourceLabel(count: number): string {
    return `${count} ${count === 1 ? 'resource' : 'resources'}`;
}

/** The tag list of App\Livewire\Tags\Show without a tag name. */
export default function TagsIndex({ shell, tags, view, canCreate }: Props) {
    const [search, setSearch] = useState('');
    const [sort, setSort] = useState('name-asc');
    const [creating, setCreating] = useState(false);
    const form = useForm({ name: '' });

    const query = search.trim().toLowerCase();
    const rows = tags
        .filter((tag) => query === '' || tag.name.toLowerCase().includes(query))
        .sort((first, second) => {
            if (sort === 'resources-desc') {
                return second.resourceCount - first.resourceCount || first.name.localeCompare(second.name);
            }
            const order = first.name.localeCompare(second.name);

            return sort === 'name-desc' ? -order : order;
        });

    const switchView = (next: 'grid' | 'table') => {
        router.get('/tags', { view: next }, { preserveState: true, replace: true });
    };

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.post('/tags', { preserveScroll: true });
    };

    return (
        <AppShell shell={shell} title="Tags">
            <div className="flex min-w-0 flex-col gap-5">
                <header className="flex flex-wrap items-start justify-between gap-3">
                    <div>
                        <h1 className="text-2xl font-semibold tracking-tight">Tags</h1>
                        <p className="text-muted-foreground mt-1 text-[13px]">
                            {tags.length === 0
                                ? 'Group applications and services for bulk deploys'
                                : `${tags.length} ${tags.length === 1 ? 'tag' : 'tags'} for bulk deploys and grouping`}
                        </p>
                    </div>
                    {canCreate ? (
                        <Button size="sm" onClick={() => setCreating(true)}>
                            <Plus aria-hidden="true" className="size-3.5" />
                            New tag
                        </Button>
                    ) : null}
                </header>

                {tags.length === 0 ? (
                    <div className="bg-card rounded-xl border p-8 text-center">
                        <TagIcon aria-hidden="true" className="text-muted-foreground mx-auto size-6" />
                        <h2 className="mt-3 text-[13px] font-semibold">No tags yet</h2>
                        <p className="text-muted-foreground mx-auto mt-1 max-w-md text-[12px]">
                            Create a tag, then connect it to resources to group related deployments.
                        </p>
                    </div>
                ) : (
                    <>
                        <div className="flex flex-wrap items-end justify-between gap-3">
                            <div className="relative w-full sm:max-w-sm">
                                <Search
                                    aria-hidden="true"
                                    className="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2"
                                />
                                <Input
                                    type="search"
                                    aria-label="Search tags"
                                    placeholder="Search tags"
                                    className="pl-8"
                                    value={search}
                                    onChange={(event) => setSearch(event.target.value)}
                                />
                            </div>
                            <div className="flex flex-wrap items-end gap-2">
                                <SelectField
                                    id="tags-sort"
                                    label="Sort"
                                    value={sort}
                                    options={SORTS}
                                    onChange={setSort}
                                />
                                <div className="flex items-center gap-1" role="group" aria-label="View">
                                    <Button
                                        size="icon"
                                        variant={view === 'grid' ? 'secondary' : 'outline'}
                                        aria-label="Grid view"
                                        aria-pressed={view === 'grid'}
                                        onClick={() => switchView('grid')}
                                    >
                                        <LayoutGrid aria-hidden="true" />
                                    </Button>
                                    <Button
                                        size="icon"
                                        variant={view === 'table' ? 'secondary' : 'outline'}
                                        aria-label="Table view"
                                        aria-pressed={view === 'table'}
                                        onClick={() => switchView('table')}
                                    >
                                        <List aria-hidden="true" />
                                    </Button>
                                    <Link
                                        href="/canvas/tags"
                                        aria-label="Canvas view"
                                        className={buttonVariants({ variant: 'outline', size: 'icon' })}
                                    >
                                        <Network aria-hidden="true" className="size-4" />
                                    </Link>
                                </div>
                            </div>
                        </div>

                        {rows.length === 0 ? (
                            <p className="bg-card text-muted-foreground rounded-xl border p-8 text-center text-[13px]">
                                No matching tags. Try a different search.
                            </p>
                        ) : view === 'grid' ? (
                            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                                {rows.map((tag) => (
                                    <Link
                                        key={tag.id}
                                        href={tag.href}
                                        aria-label={`Open ${tag.name}`}
                                        className="bg-card hover:bg-muted/50 flex min-h-28 flex-col rounded-xl border p-3 transition-colors"
                                    >
                                        <div className="flex items-start gap-3">
                                            <span className="bg-muted flex size-8 shrink-0 items-center justify-center rounded-lg border">
                                                <TagIcon aria-hidden="true" className="size-4" />
                                            </span>
                                            <span className="min-w-0">
                                                <span className="block truncate text-[13px] font-semibold">
                                                    {tag.name}
                                                </span>
                                                <span className="text-muted-foreground block text-[11px]">
                                                    Team tag
                                                </span>
                                            </span>
                                        </div>
                                        <span className="text-muted-foreground mt-auto pt-4 text-[11px]">
                                            {resourceLabel(tag.resourceCount)}
                                        </span>
                                    </Link>
                                ))}
                            </div>
                        ) : (
                            <div className="bg-card overflow-hidden rounded-xl border">
                                <div
                                    className={cn(
                                        'text-muted-foreground grid grid-cols-[minmax(0,1fr)_5rem] gap-3 border-b px-4 py-2.5 text-[11px] font-medium',
                                        'sm:grid-cols-[minmax(0,1fr)_6rem_6rem_6rem]',
                                    )}
                                >
                                    <span>Tag</span>
                                    <span>Resources</span>
                                    <span className="hidden sm:block">Applications</span>
                                    <span className="hidden sm:block">Services</span>
                                </div>
                                {rows.map((tag) => (
                                    <Link
                                        key={tag.id}
                                        href={tag.href}
                                        aria-label={`Open ${tag.name}`}
                                        className="hover:bg-muted/50 grid min-h-14 grid-cols-[minmax(0,1fr)_5rem] items-center gap-3 border-b px-4 py-2.5 text-[12px] last:border-b-0 sm:grid-cols-[minmax(0,1fr)_6rem_6rem_6rem]"
                                    >
                                        <span className="truncate text-[13px] font-semibold">{tag.name}</span>
                                        <span>{tag.resourceCount}</span>
                                        <span className="hidden sm:block">{tag.applicationsCount}</span>
                                        <span className="hidden sm:block">{tag.servicesCount}</span>
                                    </Link>
                                ))}
                            </div>
                        )}
                    </>
                )}
            </div>

            <NewTagDialog open={creating} onOpenChange={setCreating} form={form} onSubmit={submit} />
        </AppShell>
    );
}

export function NewTagDialog({
    open,
    onOpenChange,
    form,
    onSubmit,
}: {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    form: ReturnType<typeof useForm<{ name: string }>>;
    onSubmit: (event: FormEvent) => void;
}) {
    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent>
                <form onSubmit={onSubmit} className="grid gap-4">
                    <DialogHeader>
                        <DialogTitle>New tag</DialogTitle>
                        <DialogDescription>A tag name has no spaces. Tags are lowercase.</DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-1.5">
                        <Label htmlFor="new-tag-name">Name</Label>
                        <Input
                            id="new-tag-name"
                            value={form.data.name}
                            autoFocus
                            aria-invalid={form.errors.name ? true : undefined}
                            onChange={(event) => form.setData('name', event.target.value)}
                        />
                        {form.errors.name ? (
                            <p role="alert" className="text-destructive-foreground text-[12px]">
                                {form.errors.name}
                            </p>
                        ) : null}
                    </div>
                    <DialogFooter>
                        <Button type="submit" disabled={form.processing}>
                            Create tag
                        </Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
