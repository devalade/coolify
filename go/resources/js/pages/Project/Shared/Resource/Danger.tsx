import U12DangerPanel from '@/components/shared/u12-danger-panel';
import U12Frame from '@/components/shared/u12-frame';
import type { U12PageProps, U12DangerProps } from '@/components/shared/u12-types';

interface Props extends U12PageProps {
    danger: U12DangerProps;
}

/** The danger zone screen of an application, a service, or a database. */
export default function Danger({ frame, danger }: Props) {
    return (
        <U12Frame frame={frame} section="danger">
            <U12DangerPanel base={frame.base} danger={danger} />
        </U12Frame>
    );
}
