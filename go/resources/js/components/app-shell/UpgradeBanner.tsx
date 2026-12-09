import { router } from '@inertiajs/react';
import { ArrowUpCircle } from 'lucide-react';

import { Button } from '@/components/ui/button';

import type { ShellUpgrade } from './types';

interface UpgradeBannerProps {
    upgrade: ShellUpgrade;
}

/** The upgrade banner of App\Livewire\Upgrade. */
export function UpgradeBanner({ upgrade }: UpgradeBannerProps) {
    if (!upgrade.available) {
        return null;
    }

    const label = upgrade.latestVersion ? `Update available: v${upgrade.latestVersion}` : 'Update available';

    return (
        <div className="hidden items-center gap-2 rounded-lg border border-primary/30 bg-primary/5 px-2 py-1 md:flex">
            <ArrowUpCircle aria-hidden="true" className="text-primary size-3.5 shrink-0" />
            <span className="text-[12px] font-medium">{label}</span>
            {upgrade.canUpgrade ? (
                <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    className="h-6 px-2 text-[11px]"
                    onClick={() => router.post('/upgrade')}
                >
                    Update
                </Button>
            ) : null}
        </div>
    );
}
