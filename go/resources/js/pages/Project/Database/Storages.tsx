import type { Shell } from '@/components/app-shell/types';
import U10DatabaseShell from '@/components/database/u10-database-shell';
import U10StoragesPanel from '@/components/shared/u10-storages-panel';
import type { U10StoragesPage } from '@/components/shared/u10-types';

interface Props {
    shell: Shell;
    page: U10StoragesPage;
}

/** The persistent storage screen of a standalone database, shared with U-10. */
export default function DatabaseStorages({ shell, page }: Props) {
    const base = `/project/${page.project.uuid}/environment/${page.environment.uuid}/database/${page.resource.uuid}`;

    return (
        <U10DatabaseShell
            shell={shell}
            project={page.project}
            environment={page.environment}
            database={page.resource}
            active="storage"
        >
            <U10StoragesPanel page={page} base={base} />
        </U10DatabaseShell>
    );
}
