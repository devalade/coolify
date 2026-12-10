import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import U24ScanSettings from '@/components/imagescan/U24ScanSettings';
import type { U24Settings } from '@/components/imagescan/u24-types';
import TeamTabs, { type TeamNav } from '@/components/team/TeamTabs';

interface Props {
    shell: Shell;
    nav: TeamNav;
    settings: U24Settings;
}

export default function ImageScanning({ shell, nav, settings }: Props) {
    return (
        <AppShell shell={shell} title="Team">
            <div className="flex flex-col gap-5">
                <TeamTabs active="image-scanning" nav={nav} />
                <U24ScanSettings settings={settings} title="Image scanning" />
            </div>
        </AppShell>
    );
}
