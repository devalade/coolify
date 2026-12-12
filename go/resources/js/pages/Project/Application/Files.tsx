import type { Shell } from '@/components/app-shell/types';
import ApplicationShell from '@/components/application/ApplicationShell';
import type { ApplicationScreen } from '@/components/application/types';
import U10bFilesPanel from '@/components/shared/u10b-files-panel';
import type { U10bFilesPage } from '@/components/shared/u10b-files-types';

interface Props {
    shell: Shell;
    screen: ApplicationScreen;
    files: U10bFilesPage;
}

/** The file browser of an application (U-10b). */
export default function ApplicationFiles({ screen, files }: Props) {
    return (
        <ApplicationShell screen={screen} active="files">
            <U10bFilesPanel files={files} />
        </ApplicationShell>
    );
}
