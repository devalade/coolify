import type { Shell } from '@/components/app-shell/types';
import ServiceShell from '@/components/service/ServiceShell';
import type { U08Environment, U08Project, U08Service } from '@/components/service/types';
import U11TerminalPanel from '@/components/shared/u11-terminal-panel';
import type { U11TerminalPage } from '@/components/shared/u11-types';

interface Props {
    shell: Shell;
    project: U08Project;
    environment: U08Environment;
    service: U08Service;
    terminal: U11TerminalPage;
}

/** The terminal screen of a service (U-11). */
export default function ServiceTerminal({ shell, project, environment, service, terminal }: Props) {
    return (
        <ServiceShell shell={shell} project={project} environment={environment} service={service} active="terminal">
            <U11TerminalPanel terminal={terminal} />
        </ServiceShell>
    );
}
