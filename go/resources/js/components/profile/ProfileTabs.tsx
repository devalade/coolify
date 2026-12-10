import { Link } from '@inertiajs/react';

import { cn } from '@/lib/utils';

/** The two profile screens of the user menu: the account and the browser appearance. */
export default function ProfileTabs({ active }: { active: 'profile' | 'appearance' }) {
    const tabs = [
        { key: 'profile', label: 'Profile', href: '/profile' },
        { key: 'appearance', label: 'Appearance', href: '/profile/appearance' },
    ];

    return (
        <nav aria-label="Profile" className="border-b">
            <ul className="flex flex-wrap gap-1">
                {tabs.map((tab) => (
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
