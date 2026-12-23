import { Link, router } from '@inertiajs/react';
import { BookOpen, Heart, LogOut, MessageSquare, Palette, Sparkles, UserRound } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';

import { HelpDialog } from './HelpDialog';
import { WhatsNewDialog } from './WhatsNewDialog';
import type { ShellUser } from './types';

interface AccountMenuProps {
    user: ShellUser;
    changelogUnread: number;
    sponsor: boolean;
}

/** The account menu of components/top-user-menu.blade.php. */
export function AccountMenu({ user, changelogUnread, sponsor }: AccountMenuProps) {
    const [open, setOpen] = useState(false);
    const ref = useRef<HTMLDivElement>(null);
    const [helpOpen, setHelpOpen] = useState(false);
    const [whatsNewOpen, setWhatsNewOpen] = useState(false);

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

    return (
        <div className="relative" ref={ref}>
            <button
                type="button"
                title={user.name}
                aria-label={`Account menu for ${user.name}`}
                onClick={() => setOpen((value) => !value)}
                className="flex h-8 items-center gap-2 rounded-lg px-2 transition-colors hover:bg-accent"
            >
                <span
                    aria-hidden="true"
                    className="flex size-5 shrink-0 items-center justify-center overflow-hidden rounded-full bg-muted text-[11px] font-semibold"
                >
                    {user.avatarUrl ? (
                        <img src={user.avatarUrl} alt="" className="size-full object-cover" />
                    ) : (
                        user.initial
                    )}
                </span>
                <span className="hidden max-w-32 truncate text-xs font-medium lg:block">{user.name}</span>
            </button>

            {open ? (
                <>
                    <div className="bg-popover text-popover-foreground absolute right-0 z-50 mt-1 w-56 rounded-lg border p-1 shadow-dropdown">
                        <div className="px-2 py-1.5">
                            <p className="truncate text-[13px] font-semibold">{user.name}</p>
                            <p className="text-muted-foreground truncate text-[11px]">{user.email}</p>
                        </div>
                        <div className="my-1 h-px bg-border" />
                        <Link
                            href="/profile"
                            className="flex items-center gap-2 rounded-md px-2 py-1.5 text-[13px] hover:bg-accent"
                        >
                            <UserRound aria-hidden="true" className="size-4 opacity-80" />
                            Profile
                        </Link>
                        <Link
                            href="/profile/appearance"
                            className="flex items-center gap-2 rounded-md px-2 py-1.5 text-[13px] hover:bg-accent"
                        >
                            <Palette aria-hidden="true" className="size-4 opacity-80" />
                            Appearance
                        </Link>
                        <div className="my-1 h-px bg-border" />
                        <button
                            type="button"
                            onClick={() => {
                                setOpen(false);
                                setWhatsNewOpen(true);
                            }}
                            className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[13px] hover:bg-accent"
                        >
                            <Sparkles aria-hidden="true" className="size-4 opacity-80" />
                            What&apos;s New
                            {changelogUnread > 0 ? (
                                <span className="bg-primary text-primary-foreground ml-auto flex h-4 min-w-4 items-center justify-center rounded-full px-1 text-[10px]">
                                    {changelogUnread > 9 ? '9+' : changelogUnread}
                                </span>
                            ) : null}
                        </button>
                        <a
                            href="https://coolify.io/docs"
                            target="_blank"
                            rel="noopener noreferrer"
                            className="flex items-center gap-2 rounded-md px-2 py-1.5 text-[13px] hover:bg-accent"
                        >
                            <BookOpen aria-hidden="true" className="size-4 opacity-80" />
                            Documentation
                        </a>
                        <button
                            type="button"
                            onClick={() => {
                                setOpen(false);
                                setHelpOpen(true);
                            }}
                            className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[13px] hover:bg-accent"
                        >
                            <MessageSquare aria-hidden="true" className="size-4 opacity-80" />
                            Feedback
                        </button>
                        {sponsor ? (
                            <a
                                href="https://coolify.io/sponsorships"
                                target="_blank"
                                rel="noopener noreferrer"
                                className="flex items-center gap-2 rounded-md px-2 py-1.5 text-[13px] hover:bg-accent"
                            >
                                <Heart aria-hidden="true" className="size-4 text-pink-500" />
                                Sponsor us
                            </a>
                        ) : null}
                        <div className="my-1 h-px bg-border" />
                        <button
                            type="button"
                            onClick={() => router.post('/logout')}
                            className="text-destructive flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[13px] hover:bg-accent"
                        >
                            <LogOut aria-hidden="true" className="size-4" />
                            Log out
                        </button>
                    </div>
                </>
            ) : null}

            <HelpDialog open={helpOpen} onOpenChange={setHelpOpen} />
            <WhatsNewDialog open={whatsNewOpen} onOpenChange={setWhatsNewOpen} />
        </div>
    );
}
