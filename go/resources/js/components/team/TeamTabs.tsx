import { Link } from '@inertiajs/react';

import { cn } from '@/lib/utils';

export interface TeamNav {
    audit: boolean;
    admin: boolean;
    danger: boolean;
}

export interface Pagination {
    page: number;
    lastPage: number;
    perPage: number;
    total: number;
    from: number;
    to: number;
}

/** The team tabs of components/team/settings-layout.blade.php. */
export default function TeamTabs({ active, nav }: { active: string; nav: TeamNav }) {
    const tabs = [
        { key: 'general', label: 'General', href: '/team', show: true },
        { key: 'members', label: 'Members', href: '/team/members', show: true },
        { key: 'image-scanning', label: 'Image scanning', href: '/team/image-scanning', show: true },
        { key: 'audit-log', label: 'Audit log', href: '/team/audit-log', show: nav.audit },
        { key: 'admin', label: 'Admin View', href: '/team/admin', show: nav.admin },
        { key: 'danger', label: 'Danger Zone', href: '/team/danger', show: nav.danger },
    ].filter((tab) => tab.show);

    return (
        <nav aria-label="Team" className="border-b">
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
