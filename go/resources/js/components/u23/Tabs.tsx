import { Link } from '@inertiajs/react';

import { cn } from '@/lib/utils';

export interface U23Tab {
    key: string;
    label: string;
    href: string;
    show?: boolean;
}

/** A row of page tabs, the same shape as the settings and security tabs. */
export default function U23Tabs({ label, active, tabs }: { label: string; active: string; tabs: U23Tab[] }) {
    return (
        <nav aria-label={label} className="border-b">
            <ul className="flex flex-wrap gap-1">
                {tabs
                    .filter((tab) => tab.show !== false)
                    .map((tab) => (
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
