import { Link } from '@inertiajs/react';

import { cn } from '@/lib/utils';

/** The Plan and Pricing tabs of the subscription pages (dashboard/navbar.blade.php). */
export default function SubscriptionTabs({ active, hasPlan }: { active: 'plan' | 'pricing'; hasPlan: boolean }) {
    const tabs = [
        { key: 'plan', label: 'Plan', href: '/subscription', show: hasPlan },
        { key: 'pricing', label: 'Pricing', href: '/subscription/new', show: true },
    ].filter((tab) => tab.show);

    return (
        <nav aria-label="Subscription" className="border-b">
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
