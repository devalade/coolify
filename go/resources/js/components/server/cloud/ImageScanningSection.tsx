import { SettingsSection } from '@/components/server/ServerShell';

import { CloudSelect } from './CloudSelect';

/** The "Scan images for vulnerabilities" choice at the end of the order forms. */
export function ImageScanningSection({ value, onChange }: { value: string; onChange: (value: string) => void }) {
    return (
        <SettingsSection
            title="Image scanning"
            description="Scan the images on this server for known vulnerabilities. You can change this later in the security settings of the server."
        >
            <div className="max-w-sm">
                <CloudSelect
                    id="cloud-scan-images"
                    label="Scan images for vulnerabilities"
                    value={value}
                    options={[
                        { value: 'off', label: 'Off' },
                        { value: 'on', label: 'On' },
                    ]}
                    placeholder="Off"
                    optional
                    onChange={onChange}
                    helper="By default, scans use up to 1 CPU and 1 GB of memory while they run, and about 1.2 GB of disk, plus temporary space for one image."
                />
            </div>
        </SettingsSection>
    );
}
