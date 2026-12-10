import { router, useForm } from '@inertiajs/react';
import { Search, UserRound } from 'lucide-react';
import type { FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

interface FoundUser {
    id: number;
    name: string;
    email: string;
    hasActiveSubscription: boolean;
}

interface AdminPage {
    currentUser: FoundUser;
    activeSubscribers: number;
    inactiveSubscribers: number;
    impersonating: boolean;
    canSwitch: boolean;
    search: string;
    foundUsers: FoundUser[];
}

/** The instance admin page of App\Livewire\Admin\Index: subscribers, user lookup, switch user. */
export default function AdminIndex({ shell, admin }: { shell: Shell; admin: AdminPage }) {
    const form = useForm({ search: admin.search });

    const submit = (event: FormEvent) => {
        event.preventDefault();
        router.get('/admin', form.data.search === '' ? {} : { search: form.data.search }, { preserveState: true });
    };

    return (
        <AppShell shell={shell} title="Admin">
            <div className="flex min-w-0 flex-col gap-5">
                <header>
                    <h1 className="text-2xl font-semibold tracking-tight">Admin</h1>
                    <p className="text-muted-foreground mt-1 text-[13px]">Subscribers and account lookup.</p>
                </header>

                <section className="grid gap-3 sm:grid-cols-3">
                    <div className="bg-card rounded-xl border p-4">
                        <div className="text-muted-foreground text-xs font-medium">Current user</div>
                        <div className="mt-2 truncate text-sm font-semibold">{admin.currentUser.name}</div>
                        <div className="text-muted-foreground mt-0.5 truncate text-xs">{admin.currentUser.email}</div>
                    </div>
                    <div className="bg-card rounded-xl border p-4">
                        <div className="text-muted-foreground text-xs font-medium">Active subscribers</div>
                        <div className="mt-2 text-2xl font-semibold tracking-tight">{admin.activeSubscribers}</div>
                    </div>
                    <div className="bg-card rounded-xl border p-4">
                        <div className="text-muted-foreground text-xs font-medium">Inactive subscribers</div>
                        <div className="mt-2 text-2xl font-semibold tracking-tight">{admin.inactiveSubscribers}</div>
                    </div>
                </section>

                {admin.impersonating ? (
                    <Alert>
                        <AlertTitle>Impersonation is active</AlertTitle>
                        <AlertDescription>
                            <div className="flex flex-wrap items-center justify-between gap-3">
                                <span>You are viewing Coolify as {admin.currentUser.name}.</span>
                                <Button size="sm" variant="outline" onClick={() => router.post('/admin/back')}>
                                    Return to root user
                                </Button>
                            </div>
                        </AlertDescription>
                    </Alert>
                ) : null}

                <section className="bg-card rounded-xl border">
                    <div className="border-b px-4 py-3">
                        <h2 className="text-[13px] font-semibold">User lookup</h2>
                        <p className="text-muted-foreground text-[12px]">
                            Find an account and switch into it for support or administration.
                        </p>
                    </div>
                    <form onSubmit={submit} className="flex items-end gap-2 border-b p-4">
                        <div className="flex max-w-md flex-1 flex-col gap-1.5">
                            <Label htmlFor="admin-search">Name or email</Label>
                            <Input
                                id="admin-search"
                                value={form.data.search}
                                placeholder="Search for a user..."
                                onChange={(event) => form.setData('search', event.target.value)}
                            />
                        </div>
                        <Button type="submit" variant="outline">
                            <Search aria-hidden="true" className="size-4" />
                            Search
                        </Button>
                    </form>

                    {admin.search === '' ? (
                        <EmptyState title="Search for an account" text="Enter a name or email address to begin." />
                    ) : admin.foundUsers.length === 0 ? (
                        <EmptyState title="No users found" text={`No account matches ${admin.search}.`} />
                    ) : (
                        <>
                            <ul className="divide-y">
                                {admin.foundUsers.map((user) => (
                                    <li
                                        key={user.id}
                                        className="grid min-h-12 grid-cols-[minmax(0,1fr)_auto] items-center gap-3 px-4 py-2 sm:grid-cols-[minmax(0,1fr)_minmax(0,1.2fr)_6rem_auto]"
                                    >
                                        <span className="truncate text-[13px] font-semibold">{user.name}</span>
                                        <span className="text-muted-foreground hidden truncate text-[12px] sm:block">
                                            {user.email}
                                        </span>
                                        <span className="hidden sm:block">
                                            <Badge variant={user.hasActiveSubscription ? 'default' : 'outline'}>
                                                {user.hasActiveSubscription ? 'Active' : 'Inactive'}
                                            </Badge>
                                        </span>
                                        <span className="flex justify-end">
                                            {admin.canSwitch ? (
                                                <Button
                                                    size="sm"
                                                    variant="outline"
                                                    onClick={() => router.post(`/admin/users/${user.id}/switch`)}
                                                >
                                                    Switch user
                                                </Button>
                                            ) : null}
                                        </span>
                                    </li>
                                ))}
                            </ul>
                            <p className="text-muted-foreground border-t px-4 py-3 text-[11px]">
                                {admin.foundUsers.length} matching {admin.foundUsers.length === 1 ? 'user' : 'users'}
                            </p>
                        </>
                    )}
                </section>
            </div>
        </AppShell>
    );
}

function EmptyState({ title, text }: { title: string; text: string }) {
    return (
        <div className="p-8 text-center">
            <UserRound aria-hidden="true" className="text-muted-foreground mx-auto size-6" />
            <h3 className="mt-3 text-[13px] font-semibold">{title}</h3>
            <p className="text-muted-foreground mt-1 text-[12px]">{text}</p>
        </div>
    );
}
