import type { Shell } from '@/components/app-shell/types';
import ApplicationShell from '@/components/application/ApplicationShell';
import type { ApplicationScreen } from '@/components/application/types';
import U11TerminalPanel from '@/components/shared/u11-terminal-panel';
import type { U11TerminalPage } from '@/components/shared/u11-types';

interface Props {
    shell: Shell;
    screen: ApplicationScreen;
    terminal: U11TerminalPage;
}

/** The terminal screen of an application (U-11). */
export default function ApplicationTerminal({ screen, terminal }: Props) {
    return (
        <ApplicationShell screen={screen} active="terminal">
            <U11TerminalPanel terminal={terminal} />
        </ApplicationShell>
    );
}
