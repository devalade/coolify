import { router, usePage } from '@inertiajs/react';
import { ChevronsUpDown, Plus } from 'lucide-react';
import { useEffect, useRef, useState, type FormEvent } from 'react';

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
import { cn } from '@/lib/utils';

import type { ShellTeam } from './types';

interface TeamSwitcherProps {
    team: ShellTeam;
    teams: ShellTeam[];
}

/** The navbar switcher of App\Livewire\SwitchTeam. */
export function TeamSwitcher({ team, teams }: TeamSwitcherProps) {
    const [open, setOpen] = useState(false);
    const ref = useRef<HTMLDivElement>(null);
    const [creating, setCreating] = useState(false);
    const [name, setName] = useState('');
    const [processing, setProcessing] = useState(false);
    const errors = usePage().props.errors as Record<string, string> | undefined;

    useEffect(() => {
        if (!open) {
            return;
        }
        const onKeyDown = (event: KeyboardEvent) => {
            if (event.key === 'Escape') {
                setOpen(false);
            }
        };
        // A click outside closes the menu without a backdrop that would cover its own button.
        const onMouseDown = (event: MouseEvent) => {
            if (!ref.current?.contains(event.target as Node)) {
                setOpen(false);
            }
        };
        window.addEventListener('keydown', onKeyDown);
        document.addEventListener('mousedown', onMouseDown);

        return () => {
            window.removeEventListener('keydown', onKeyDown);
            document.removeEventListener('mousedown', onMouseDown);
        };
    }, [open]);

    const switchTo = (id: number) => {
        setOpen(false);
        router.post('/team/switch', { team_id: id }, { preserveScroll: true });
    };

    const createTeam = (event: FormEvent) => {
        event.preventDefault();
        setProcessing(true);
        router.post(
            '/team',
            { name },
            {
                preserveScroll: true,
                onSuccess: () => {
                    setCreating(false);
                    setName('');
                },
                onFinish: () => setProcessing(false),
            },
        );
    };

    return (
        <div className="relative" ref={ref}>
            <button
                type="button"
                title="Switch team"
                aria-label={`Switch team: ${team.name}`}
                onClick={() => setOpen((value) => !value)}
                className="flex h-8 min-w-0 items-center gap-1.5 rounded-lg px-2 text-left text-[13px] font-semibold transition-colors hover:bg-accent"
            >
                <span
                    aria-hidden="true"
                    className="flex size-5 shrink-0 items-center justify-center rounded-md bg-primary/10 text-[10px] font-semibold text-primary"
                >
                    {team.name.slice(0, 1).toUpperCase()}
                </span>
                <span className="max-w-40 truncate">{team.name}</span>
                <ChevronsUpDown aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground" />
            </button>

            {open ? (
                <>
                    <div className="bg-popover text-popover-foreground absolute right-0 z-50 mt-1 w-56 rounded-lg border p-1 shadow-dropdown">
                        <div className="px-2 py-1 text-[10px] font-semibold tracking-wide text-muted-foreground uppercase">
                            Teams
                        </div>
                        {teams.map((candidate) => (
                            <button
                                key={candidate.id}
                                type="button"
                                onClick={() => switchTo(candidate.id)}
                                className={cn(
                                    'flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[13px] transition-colors hover:bg-accent',
                                    candidate.id === team.id && 'bg-accent font-medium',
                                )}
                            >
                                <span
                                    aria-hidden="true"
                                    className="flex size-5 shrink-0 items-center justify-center rounded-md bg-muted text-[10px] font-semibold"
                                >
                                    {candidate.name.slice(0, 1).toUpperCase()}
                                </span>
                                <span className="min-w-0 flex-1 truncate">{candidate.name}</span>
                            </button>
                        ))}
                        <div className="mt-1 border-t pt-1">
                            <button
                                type="button"
                                onClick={() => {
                                    setOpen(false);
                                    setCreating(true);
                                }}
                                className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[13px] transition-colors hover:bg-accent"
                            >
                                <Plus aria-hidden="true" className="size-3.5" />
                                New team
                            </button>
                        </div>
                    </div>
                </>
            ) : null}

            <Dialog open={creating} onOpenChange={setCreating}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>New team</DialogTitle>
                        <DialogDescription>Create a team and work in it right away.</DialogDescription>
                    </DialogHeader>
                    <form onSubmit={createTeam} className="flex flex-col gap-3">
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="u00-team-name">Name</Label>
                            <Input
                                id="u00-team-name"
                                value={name}
                                onChange={(event) => setName(event.target.value)}
                                autoFocus
                                required
                            />
                            {errors?.name ? <p className="text-destructive text-xs">{errors.name}</p> : null}
                        </div>
                        <DialogFooter>
                            <Button type="submit" disabled={processing}>
                                Create team
                            </Button>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>
        </div>
    );
}
