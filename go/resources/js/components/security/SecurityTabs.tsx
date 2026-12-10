import { Link } from '@inertiajs/react';
import { cn } from '@/lib/utils';

const TABS = [
    { key: 'private-key', label: 'Private Keys', href: '/security/private-key' },
    { key: 'api-tokens', label: 'API Tokens', href: '/security/api-tokens' },
    { key: 'cloud-tokens', label: 'Cloud Tokens', href: '/security/cloud-tokens' },
    { key: 'integration-tokens', label: 'Integration Tokens', href: '/security/integration-tokens' },
    { key: 'cloud-init-scripts', label: 'Cloud-Init Scripts', href: '/security/cloud-init-scripts' },
];

/** The Keys & Tokens tabs of components/security/settings-layout.blade.php. */
export default function SecurityTabs({ active }: { active: string }) {
    return (
        <nav aria-label="Keys and tokens" className="border-b">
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
