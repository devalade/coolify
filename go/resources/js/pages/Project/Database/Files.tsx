import type { Shell } from '@/components/app-shell/types';
import U10DatabaseShell from '@/components/database/u10-database-shell';
import U10bFilesPanel from '@/components/shared/u10b-files-panel';
import type { U10bFilesPage } from '@/components/shared/u10b-files-types';
import type { U10Environment, U10Project, U10Resource } from '@/components/shared/u10-types';

interface Props {
    shell: Shell;
    page: { project: U10Project; environment: U10Environment; resource: U10Resource };
    files: U10bFilesPage;
}

/** The file browser of a standalone database (U-10b). */
export default function DatabaseFiles({ shell, page, files }: Props) {
    return (
        <U10DatabaseShell
            shell={shell}
            project={page.project}
            environment={page.environment}
            database={page.resource}
            active="files"
        >
            <U10bFilesPanel files={files} />
        </U10DatabaseShell>
    );
}
