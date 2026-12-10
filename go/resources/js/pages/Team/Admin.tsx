import { router } from '@inertiajs/react';
import { Search, Trash2 } from 'lucide-react';
import { useEffect, useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import TablePager from '@/components/team/TablePager';
import TeamTabs, { type Pagination, type TeamNav } from '@/components/team/TeamTabs';
import { Button } from '@/components/ui/button';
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

interface AdminUser {
    id: number;
    name: string;
    email: string;
    initial: string;
}

interface Filters {
    search: string;
    teamFilter: string;
    sort: string;
}

interface Props {
    shell: Shell;
    nav: TeamNav;
    users: AdminUser[];
    pagination: Pagination;
    filters: Filters;
}

export default function Admin({ shell, nav, users, pagination, filters }: Props) {
    const [search, setSearch] = useState(filters.search);
    const [deleting, setDeleting] = useState<AdminUser | null>(null);
    const [confirmation, setConfirmation] = useState('');
    const [password, setPassword] = useState('');
    const [error, setError] = useState('');

    const visit = (change: Partial<Filters> & { page?: number; perPage?: number }) => {
        const next = { ...filters, perPage: pagination.perPage, ...change };
        router.get(
            '/team/admin',
            {
                search: next.search || undefined,
                teamFilter: next.teamFilter === 'all' ? undefined : next.teamFilter,
                sort: next.sort === 'name_asc' ? undefined : next.sort,
                perPage: next.perPage === 10 ? undefined : next.perPage,
                page: change.page && change.page > 1 ? change.page : undefined,
            },
            { preserveState: true, preserveScroll: true, replace: true },
        );
    };

    useEffect(() => {
        if (search === filters.search) {
            return;
        }
        const timer = window.setTimeout(() => visit({ search }), 300);

        return () => window.clearTimeout(timer);
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [search]);

    const close = () => {
        setDeleting(null);
        setConfirmation('');
        setPassword('');
        setError('');
    };

    const destroy = () => {
        if (!deleting) {
            return;
        }
        router.delete(`/team/admin/users/${deleting.id}`, {
            data: { password },
            preserveScroll: true,
            onError: (bag) => setError(bag.password ?? 'The user could not be deleted.'),
            onSuccess: close,
        });
    };

    return (
        <AppShell shell={shell} title="Team admin">
            <div className="flex flex-col gap-5">
                <TeamTabs active="admin" nav={nav} />

                <section className="bg-card rounded-xl border">
                    <header className="border-b px-4 py-3">
                        <h2 className="text-[13px] font-semibold">Instance users</h2>
                    </header>

                    <div className="flex flex-col gap-2 border-b p-3 sm:flex-row sm:items-center sm:justify-between">
                        <div className="relative w-full max-w-sm">
                            <Search
                                aria-hidden="true"
                                className="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2"
                            />
                            <Input
                                type="search"
                                aria-label="Search users"
                                placeholder="Search users"
                                className="h-8 pl-8 text-[12px]"
                                value={search}
                                onChange={(event) => setSearch(event.target.value)}
                            />
                        </div>
                        <div className="flex gap-2">
                            <select
                                aria-label="Filter by team"
                                value={filters.teamFilter}
                                onChange={(event) => visit({ teamFilter: event.target.value })}
                                className="border-input h-8 rounded-md border bg-transparent px-2 text-[12px]"
                            >
                                <option value="all">All users</option>
                                <option value="current">Current team</option>
                                <option value="outside">Outside team</option>
                            </select>
                            <select
                                aria-label="Sort users"
                                value={filters.sort}
                                onChange={(event) => visit({ sort: event.target.value })}
                                className="border-input h-8 rounded-md border bg-transparent px-2 text-[12px]"
                            >
                                <option value="name_asc">Name A-Z</option>
                                <option value="name_desc">Name Z-A</option>
                                <option value="email_asc">Email A-Z</option>
                                <option value="email_desc">Email Z-A</option>
                            </select>
                        </div>
                    </div>

                    {users.length === 0 ? (
                        <p className="text-muted-foreground p-6 text-center text-[13px]">
                            No users found. Try a different name or email address.
                        </p>
                    ) : (
                        <div className="overflow-x-auto">
                            <table className="w-full min-w-[480px] text-left text-[13px]">
                                <thead className="text-muted-foreground text-[11px] uppercase">
                                    <tr className="border-b">
                                        <th className="px-4 py-2 font-medium">Name</th>
                                        <th className="px-4 py-2 font-medium">Email</th>
                                        <th className="px-4 py-2 text-right font-medium">Actions</th>
                                    </tr>
                                </thead>
                                <tbody className="divide-y">
                                    {users.map((user) => (
                                        <tr key={user.id}>
                                            <td className="px-4 py-2.5">
                                                <div className="flex items-center gap-2">
                                                    <span className="bg-muted flex size-7 shrink-0 items-center justify-center rounded-lg text-[11px] font-semibold">
                                                        {user.initial}
                                                    </span>
                                                    <span className="truncate font-medium">{user.name}</span>
                                                </div>
                                            </td>
                                            <td className="text-muted-foreground px-4 py-2.5 text-[12px]">
                                                {user.email}
                                            </td>
                                            <td className="px-4 py-2.5 text-right">
                                                <Button
                                                    type="button"
                                                    variant="ghost"
                                                    size="sm"
                                                    aria-label={`Delete ${user.name}`}
                                                    onClick={() => setDeleting(user)}
                                                >
                                                    <Trash2
                                                        aria-hidden="true"
                                                        className="text-destructive-foreground size-3.5"
                                                    />
                                                </Button>
                                            </td>
                                        </tr>
                                    ))}
                                </tbody>
                            </table>
                        </div>
                    )}

                    {users.length > 0 ? (
                        <TablePager
                            pagination={pagination}
                            onPage={(page) => visit({ page })}
                            onPerPage={(perPage) => visit({ perPage })}
                        />
                    ) : null}
                </section>
            </div>

            <Dialog open={deleting !== null} onOpenChange={(open) => !open && close()}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Confirm user deletion?</DialogTitle>
                        <DialogDescription>
                            The selected user and their default team resources will be permanently deleted.
                        </DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-4">
                        <div className="grid gap-1.5">
                            <Label htmlFor="u18-delete-name">Enter the user name to confirm deletion</Label>
                            <Input
                                id="u18-delete-name"
                                value={confirmation}
                                placeholder={deleting?.name}
                                onChange={(event) => setConfirmation(event.target.value)}
                            />
                        </div>
                        <div className="grid gap-1.5">
                            <Label htmlFor="u18-delete-password">Your password</Label>
                            <Input
                                id="u18-delete-password"
                                type="password"
                                autoComplete="current-password"
                                value={password}
                                onChange={(event) => setPassword(event.target.value)}
                            />
                            {error ? <p className="text-destructive-foreground text-[11px]">{error}</p> : null}
                        </div>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={close}>
                            Cancel
                        </Button>
                        <Button variant="destructive" disabled={confirmation !== deleting?.name} onClick={destroy}>
                            Permanently delete
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </AppShell>
    );
}
