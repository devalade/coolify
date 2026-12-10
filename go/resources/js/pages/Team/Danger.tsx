import { Link, router } from '@inertiajs/react';
import { RefreshCw } from 'lucide-react';
import { useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import TeamTabs, { type TeamNav } from '@/components/team/TeamTabs';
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

interface Props {
    shell: Shell;
    nav: TeamNav;
    team: { id: number; name: string; personal: boolean };
    reason: 'ok' | 'not-owner' | 'default' | 'last' | 'subscription' | 'blockers';
    blockers: { projects: number; servers: number; sources: number };
    resources: { kind: string; name: string; href: string }[];
    canDelete: boolean;
}

function plural(count: number, noun: string): string {
    return `${count} ${noun}${count === 1 ? '' : 's'}`;
}

export default function Danger({ shell, nav, team, reason, blockers, resources, canDelete }: Props) {
    const [open, setOpen] = useState(false);
    const [confirmation, setConfirmation] = useState('');
    const [error, setError] = useState('');

    const destroy = () => {
        router.delete('/team', {
            data: { confirmation },
            onError: (bag) => setError(bag.confirmation ?? 'The team could not be deleted.'),
        });
    };

    return (
        <AppShell shell={shell} title="Team danger zone">
            <div className="flex flex-col gap-5">
                <TeamTabs active="danger" nav={nav} />

                <section className="bg-card rounded-xl border">
                    <header className="border-b px-4 py-3">
                        <h2 className="text-[13px] font-semibold">Danger zone</h2>
                        <p className="text-muted-foreground text-[11px]">
                            Destructive actions for this team cannot be undone.
                        </p>
                    </header>

                    <div className="border-destructive-foreground/30 m-4 flex flex-col gap-3 rounded-lg border p-4">
                        <h3 className="text-[13px] font-semibold">Delete team</h3>
                        <div className="text-muted-foreground flex flex-col gap-2 text-[12px]">
                            {reason === 'not-owner' ? <p>Only team owners can delete this team.</p> : null}
                            {reason === 'default' ? <p>The default team cannot be deleted.</p> : null}
                            {reason === 'last' ? <p>Your last or personal team cannot be deleted.</p> : null}
                            {reason === 'subscription' ? (
                                <p>Cancel your subscription before deleting this team.</p>
                            ) : null}
                            {reason === 'blockers' ? (
                                <>
                                    <p>This team still owns:</p>
                                    <ul className="space-y-1">
                                        {blockers.projects > 0 ? (
                                            <li>
                                                <Link
                                                    className="text-primary font-medium hover:underline"
                                                    href="/projects"
                                                >
                                                    {plural(blockers.projects, 'project')}
                                                </Link>
                                            </li>
                                        ) : null}
                                        {blockers.servers > 0 ? (
                                            <li>
                                                <Link
                                                    className="text-primary font-medium hover:underline"
                                                    href="/servers"
                                                >
                                                    {plural(blockers.servers, 'server')}
                                                </Link>
                                            </li>
                                        ) : null}
                                        {blockers.sources > 0 ? (
                                            <li>
                                                <Link
                                                    className="text-primary font-medium hover:underline"
                                                    href="/sources"
                                                >
                                                    {plural(blockers.sources, 'Git source')}
                                                </Link>
                                            </li>
                                        ) : null}
                                    </ul>
                                    <p>Remove or move these resources before deleting the team.</p>
                                </>
                            ) : null}
                            {reason === 'ok' ? (
                                <>
                                    <p>
                                        Permanently delete <strong className="text-foreground">{team.name}</strong> from
                                        Coolify. This action cannot be undone.
                                    </p>
                                    <ul className="space-y-1 text-[11px]">
                                        <li>All members will lose access to this team.</li>
                                        <li>This team cannot be restored from Coolify after deletion.</li>
                                    </ul>
                                </>
                            ) : null}
                        </div>
                        <div>
                            <Button
                                type="button"
                                variant="destructive"
                                size="sm"
                                disabled={!canDelete}
                                title={
                                    canDelete ? undefined : 'Resolve the requirements shown before deleting this team.'
                                }
                                onClick={() => {
                                    setConfirmation('');
                                    setError('');
                                    setOpen(true);
                                }}
                            >
                                Delete team
                            </Button>
                        </div>
                    </div>

                    {resources.length > 0 ? (
                        <div className="m-4 overflow-hidden rounded-lg border">
                            <div className="flex items-center justify-between gap-3 border-b px-3 py-2">
                                <h3 className="text-[13px] font-medium">Resources</h3>
                                <Button type="button" variant="outline" size="sm" onClick={() => router.reload()}>
                                    <RefreshCw aria-hidden="true" className="size-3.5" />
                                    Refresh
                                </Button>
                            </div>
                            <table className="w-full text-left text-[13px]">
                                <thead className="text-muted-foreground text-[11px] uppercase">
                                    <tr>
                                        <th className="px-3 py-2 font-medium">Resource</th>
                                        <th className="px-3 py-2 font-medium">Name</th>
                                    </tr>
                                </thead>
                                <tbody className="divide-y">
                                    {resources.map((resource) => (
                                        <tr key={resource.href}>
                                            <td className="px-3 py-2.5">{resource.kind}</td>
                                            <td className="px-3 py-2.5 font-medium">
                                                <Link href={resource.href}>{resource.name}</Link>
                                            </td>
                                        </tr>
                                    ))}
                                </tbody>
                            </table>
                        </div>
                    ) : null}
                </section>
            </div>

            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Confirm team deletion?</DialogTitle>
                        <DialogDescription>
                            The current team will be permanently deleted from Coolify and the database.
                        </DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-1.5">
                        <Label htmlFor="u18-delete-team">Enter the team name to confirm permanent deletion</Label>
                        <Input
                            id="u18-delete-team"
                            value={confirmation}
                            placeholder={team.name}
                            onChange={(event) => setConfirmation(event.target.value)}
                        />
                        {error ? <p className="text-destructive-foreground text-[11px]">{error}</p> : null}
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setOpen(false)}>
                            Cancel
                        </Button>
                        <Button variant="destructive" disabled={confirmation !== team.name} onClick={destroy}>
                            Permanently delete
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </AppShell>
    );
}
