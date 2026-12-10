import { Link } from '@inertiajs/react';

import { cn } from '@/lib/utils';

const TABS = [
    { key: 'general', label: 'General', href: '/settings' },
    { key: 'advanced', label: 'Advanced', href: '/settings/advanced' },
    { key: 'updates', label: 'Updates', href: '/settings/updates' },
    { key: 'oauth', label: 'Authentication', href: '/settings/oauth' },
    { key: 'email', label: 'Email', href: '/settings/email' },
    { key: 'backup', label: 'Backup', href: '/settings/backup' },
    { key: 'image-scanning', label: 'Image scanning', href: '/settings/image-scanning' },
];

/** The instance settings tabs of components/settings/layout.blade.php. */
export default function SettingsTabs({ active }: { active: string }) {
    return (
        <nav aria-label="Instance settings" className="border-b">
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
