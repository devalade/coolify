import { Link } from '@inertiajs/react';

import { cn } from '@/lib/utils';

const TABS = [
    { key: 'email', label: 'Email', href: '/notifications/email' },
    { key: 'discord', label: 'Discord', href: '/notifications/discord' },
    { key: 'telegram', label: 'Telegram', href: '/notifications/telegram' },
    { key: 'slack', label: 'Slack', href: '/notifications/slack' },
    { key: 'pushover', label: 'Pushover', href: '/notifications/pushover' },
    { key: 'webhook', label: 'Webhook', href: '/notifications/webhook' },
];

/** The channel tabs of the notification pages: the Notifications submenu of the PHP sidebar. */
export default function NotificationTabs({ active }: { active: string }) {
    return (
        <nav aria-label="Notification channels" className="border-b">
            <ul className="flex flex-wrap gap-1">
                {TABS.map((tab) => (
                    <li key={tab.key}>
                        <Link
                            href={tab.href}
                            aria-current={active === tab.key ? 'page' : undefined}
                            className={cn(
                                'inline-flex h-9 items-center rounded-t-md border-b-2 px-3 text-[13px] font-medium transition-colors',
                                active === tab.key
                                    ? 'border-primary text-foreground'
                                    : 'text-muted-foreground hover:text-foreground border-transparent',
                            )}
                        >
                            {tab.label}
                        </Link>
                    </li>
                ))}
            </ul>
        </nav>
    );
}
