import ApplicationShell from '@/components/application/ApplicationShell';
import type { ApplicationScreen } from '@/components/application/types';
import type { Shell } from '@/components/app-shell/types';
import U10StoragesPanel from '@/components/shared/u10-storages-panel';
import type { U10StoragesPage } from '@/components/shared/u10-types';

interface Props {
    shell: Shell;
    screen: ApplicationScreen;
    page: U10StoragesPage;
}

/** The persistent storage screen of an application, shared with U-10. */
export default function ApplicationStorages({ screen, page }: Props) {
    const base = `/project/${screen.project.uuid}/environment/${screen.environment.uuid}/application/${screen.application.uuid}`;

    return (
        <ApplicationShell screen={screen} active="storage">
            <U10StoragesPanel page={page} base={base} />
        </ApplicationShell>
    );
}
