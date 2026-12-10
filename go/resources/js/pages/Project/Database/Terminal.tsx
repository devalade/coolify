import type { Shell } from '@/components/app-shell/types';
import U10DatabaseShell from '@/components/database/u10-database-shell';
import type { U10Environment, U10Project, U10Resource } from '@/components/shared/u10-types';
import U11TerminalPanel from '@/components/shared/u11-terminal-panel';
import type { U11TerminalPage } from '@/components/shared/u11-types';

interface Props {
    shell: Shell;
    page: { project: U10Project; environment: U10Environment; resource: U10Resource };
    terminal: U11TerminalPage;
}

/** The terminal screen of a standalone database (U-11). */
export default function DatabaseTerminal({ shell, page, terminal }: Props) {
    return (
        <U10DatabaseShell
            shell={shell}
            project={page.project}
            environment={page.environment}
            database={page.resource}
            active="terminal"
        >
            <U11TerminalPanel terminal={terminal} />
        </U10DatabaseShell>
    );
}
