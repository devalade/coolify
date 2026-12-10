import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import U24ScanSettings from '@/components/imagescan/U24ScanSettings';
import type { U24Settings } from '@/components/imagescan/u24-types';
import SettingsTabs from '@/components/settings/SettingsTabs';

interface Props {
    shell: Shell;
    settings: U24Settings;
}

export default function ImageScanning({ shell, settings }: Props) {
    return (
        <AppShell shell={shell} title="Settings">
            <div className="flex flex-col gap-5">
                <SettingsTabs active="image-scanning" />
                <U24ScanSettings settings={settings} title="Image scanning" />
            </div>
        </AppShell>
    );
}
