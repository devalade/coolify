import { Link, usePage } from '@inertiajs/react';
import {
    Bell,
    Cloud,
    CreditCard,
    Flame,
    FileCode2,
    FolderKanban,
    GitBranch,
    HardDrive,
    KeyRound,
    LayoutDashboard,
    Menu,
    Network,
    Search,
    Settings,
    Server as ServerIcon,
    SquareTerminal,
    Tags,
    ShieldAlert,
    Users,
    Variable,
} from 'lucide-react';
import { useEffect, useState, type ReactNode } from 'react';

import { Toaster } from '@/components/ui/sonner';
import { Sheet, SheetContent, SheetDescription, SheetTitle, SheetTrigger } from '@/components/ui/sheet';
import { useRequestFailureToast } from '@/hooks/use-request-failure-toast';
import { cn } from '@/lib/utils';

import { AccountMenu } from './AccountMenu';
import { DeploymentsIndicator } from './DeploymentsIndicator';
import { GlobalSearch } from './GlobalSearch';
import { LayoutPopups } from './LayoutPopups';
import { StarToggle } from './StarToggle';
import { TeamSwitcher } from './TeamSwitcher';
import { UpgradeBanner } from './UpgradeBanner';
import type { Shell } from './types';

interface AppShellProps {
    shell: Shell;
    title: string;
    /** The trail of records above the page, as links. */
    breadcrumb?: { label: string; href: string }[];
    /** The page fills the space under the header, with no width limit or padding (the canvases). */
    fullBleed?: boolean;
    children: ReactNode;
}

interface NavItem {
    label: string;
    href: string;
    /** The path prefix that marks the item active, when it differs from href. */
    match?: string;
    icon: typeof LayoutDashboard;
}

/** The signed-in frame of the application, ported from layouts/app.blade.php. */
export default function AppShell({ shell, title, breadcrumb, fullBleed = false, children }: AppShellProps) {
    const url = usePage().url;
    const [searchOpen, setSearchOpen] = useState(false);
    useRequestFailureToast();

    useEffect(() => {
        const onKeyDown = (event: KeyboardEvent) => {
            const target = event.target as HTMLElement | null;
            const typing =
                target !== null &&
                (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable);

            if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
                event.preventDefault();
                setSearchOpen(true);

                return;
            }
            if (!typing && event.key === '/') {
                event.preventDefault();
                setSearchOpen(true);
            }
        };
        window.addEventListener('keydown', onKeyDown);

        return () => window.removeEventListener('keydown', onKeyDown);
    }, []);

    return (
        <div className="bg-background text-foreground min-h-dvh">
            <aside className="bg-sidebar border-sidebar-border fixed inset-y-0 left-0 z-30 hidden w-56 flex-col border-r lg:flex">
                <Nav shell={shell} url={url} onSearch={() => setSearchOpen(true)} />
            </aside>

            <div className="flex min-h-dvh flex-col lg:pl-56">
                <header className="bg-background/95 sticky top-0 z-20 flex h-12 shrink-0 items-center gap-2 border-b px-3 backdrop-blur">
                    <Sheet side="left">
                        <SheetTrigger
                            aria-label="Open navigation menu"
                            className="hover:bg-accent flex size-8 items-center justify-center rounded-lg lg:hidden"
                        >
                            <Menu aria-hidden="true" className="size-4" />
                        </SheetTrigger>
                        <SheetContent className="bg-sidebar w-64 p-0">
                            <SheetTitle className="sr-only">Navigation menu</SheetTitle>
                            <SheetDescription className="sr-only">Pages of this team.</SheetDescription>
                            <Nav shell={shell} url={url} onSearch={() => setSearchOpen(true)} />
                        </SheetContent>
                    </Sheet>

                    <div className="min-w-0 truncate text-[13px] font-medium">
                        {breadcrumb && breadcrumb.length > 0 ? (
                            <nav aria-label="Breadcrumb" className="flex min-w-0 items-center gap-1.5">
                                {breadcrumb.map((item, index) => (
                                    <span key={`${item.href}-${index}`} className="flex min-w-0 items-center gap-1.5">
                                        {index > 0 ? (
                                            <span aria-hidden="true" className="text-muted-foreground">
                                                /
                                            </span>
                                        ) : null}
                                        <Link href={item.href} className="truncate hover:underline">
                                            {item.label}
                                        </Link>
                                    </span>
                                ))}
                                <span aria-hidden="true" className="text-muted-foreground">
                                    /
                                </span>
                                <span className="text-muted-foreground truncate">{title}</span>
                            </nav>
                        ) : (
                            title
                        )}
                    </div>

                    <div className="ml-auto flex items-center gap-1">
                        {shell.star ? <StarToggle star={shell.star} /> : null}
                        <DeploymentsIndicator initial={shell.deployments} />
                        <UpgradeBanner upgrade={shell.upgrade} />
                        <TeamSwitcher team={shell.team} teams={shell.teams} />
                        <AccountMenu user={shell.user} changelogUnread={shell.changelogUnread} sponsor={!shell.cloud} />
                    </div>
                </header>

                <main className={cn('flex w-full flex-1 flex-col', !fullBleed && 'mx-auto max-w-7xl px-4 py-5 lg:px-6')}>{children}</main>
            </div>

            <GlobalSearch open={searchOpen} onOpenChange={setSearchOpen} />
            <LayoutPopups notificationsEnabled={shell.notificationsEnabled} sponsorship={shell.sponsorshipPopup} />
            <Toaster />
        </div>
    );
}

function Nav({ shell, url, onSearch }: { shell: Shell; url: string; onSearch: () => void }) {
    const sections = navSections(
        shell.teamWide,
        shell.instanceAdmin,
        shell.adminLink,
        shell.billingLink,
        shell.terminalAccess,
    );

    return (
        <div className="flex min-h-0 flex-1 flex-col px-2 py-2">
            <div className="flex items-baseline gap-1.5 px-2 pb-3">
                <Link href="/" className="text-[15px] font-semibold tracking-tight">
                    Coolify
                </Link>
                {shell.version ? <span className="text-muted-foreground text-[10px]">v{shell.version}</span> : null}
            </div>

            <button
                type="button"
                onClick={onSearch}
                title="Search (Press / or Ctrl+K)"
                className="text-muted-foreground mb-2 flex h-8 items-center gap-2.5 rounded-lg bg-muted px-2.5 text-[13px] transition-colors hover:bg-accent"
            >
                <Search aria-hidden="true" className="size-3.5 shrink-0" />
                <span className="flex-1 truncate text-left">Search</span>
                <kbd className="rounded border bg-background px-1.5 py-0.5 text-[10px] font-medium">Ctrl+K</kbd>
            </button>

            <nav aria-label="Main" className="flex min-h-0 flex-1 flex-col gap-0.5 overflow-y-auto">
                {sections.map((section, index) => (
                    <div key={section.label} className="flex flex-col gap-0.5">
                        {index > 0 ? (
                            <p className="text-muted-foreground mt-3 mb-1 px-2 text-[10px] font-semibold tracking-wide uppercase">
                                {section.label}
                            </p>
                        ) : null}
                        {section.items.map((item) => {
                            const active = item.href === '/' ? url === '/' : url.startsWith(item.match ?? item.href);
                            const Icon = item.icon;

                            return (
                                <Link
                                    key={item.href}
                                    href={item.href}
                                    title={item.label}
                                    aria-current={active ? 'page' : undefined}
                                    className={cn(
                                        'flex h-8 items-center gap-2.5 rounded-lg px-2 text-[13px] transition-colors hover:bg-accent',
                                        active && 'bg-accent font-medium',
                                    )}
                                >
                                    <Icon aria-hidden="true" className="size-3.5 shrink-0 opacity-80" />
                                    <span className="truncate">{item.label}</span>
                                </Link>
                            );
                        })}
                    </div>
                ))}
            </nav>

            <p className="text-muted-foreground px-2 pt-2 text-[11px]">{shell.team.name}</p>
        </div>
    );
}

function navSections(
    teamWide: boolean,
    instanceAdmin: boolean,
    adminLink: boolean,
    billingLink: string,
    terminalAccess: boolean,
): { label: string; items: NavItem[] }[] {
    const sections: { label: string; items: NavItem[] }[] = [
        {
            label: 'Workspace',
            items: [
                { label: 'Dashboard', href: '/', icon: LayoutDashboard },
                { label: 'Projects', href: '/projects', icon: FolderKanban },
                { label: 'Security', href: '/vulnerabilities', icon: ShieldAlert },
                {
                    label: 'Shared Variables',
                    href: teamWide ? '/shared-variables' : '/shared-variables/projects',
                    icon: Variable,
                },
            ],
        },
        {
            label: 'Infrastructure',
            items: [
                { label: 'Servers', href: '/servers', icon: ServerIcon },
                { label: 'Destinations', href: '/destinations', icon: Network },
                ...(teamWide ? [{ label: 'Storage', href: '/storages', icon: HardDrive }] : []),
                ...(terminalAccess && teamWide ? [{ label: 'Terminal', href: '/terminal', icon: SquareTerminal }] : []),
            ],
        },
    ];

    if (teamWide) {
        sections.push({
            label: 'Manage',
            items: [
                { label: 'Team', href: '/team', icon: Users },
                { label: 'Notifications', href: '/notifications/email', match: '/notifications', icon: Bell },
                { label: 'API Tokens', href: '/security/api-tokens', icon: KeyRound },
                { label: 'Cloud Tokens', href: '/security/cloud-tokens', icon: Cloud },
                { label: 'Cloud-Init Scripts', href: '/security/cloud-init-scripts', icon: FileCode2 },
                { label: 'Sources', href: '/sources', icon: GitBranch },
                { label: 'Tags', href: '/tags', match: '/tags', icon: Tags },
            ],
        });
    }

    if (instanceAdmin) {
        sections.push({
            label: 'Instance',
            items: [{ label: 'Settings', href: '/settings', icon: Settings }],
        });
    }

    if (billingLink !== '') {
        sections.push({
            label: 'Account',
            items: [{ label: 'Subscription', href: billingLink, match: '/subscription', icon: CreditCard }],
        });
    }

    if (adminLink) {
        const adminItem = { label: 'Admin', href: '/admin', icon: Flame };
        const instance = sections.find((section) => section.label === 'Instance');
        if (instance) {
            instance.items.push(adminItem);
        } else {
            sections.push({ label: 'Instance', items: [adminItem] });
        }
    }

    return sections;
}
