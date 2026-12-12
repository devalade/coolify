import type { Shell } from '@/components/app-shell/types';
import ServiceShell from '@/components/service/ServiceShell';
import type { U08Environment, U08Project, U08Service } from '@/components/service/types';
import U10bFilesPanel from '@/components/shared/u10b-files-panel';
import type { U10bFilesPage } from '@/components/shared/u10b-files-types';

interface Props {
    shell: Shell;
    project: U08Project;
    environment: U08Environment;
    service: U08Service;
    files: U10bFilesPage;
}

/** The file browser of a service (U-10b). */
export default function ServiceFiles({ shell, project, environment, service, files }: Props) {
    return (
        <ServiceShell shell={shell} project={project} environment={environment} service={service} active="files">
            <U10bFilesPanel files={files} />
        </ServiceShell>
    );
}
