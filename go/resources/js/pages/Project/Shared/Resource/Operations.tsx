import U12OperationsPanel from '@/components/shared/u12-operations-panel';
import U12Frame from '@/components/shared/u12-frame';
import type { U12PageProps, U12OperationsProps } from '@/components/shared/u12-types';

interface Props extends U12PageProps {
    operations: U12OperationsProps;
}

/** The resource operations screen of an application, a service, or a database. */
export default function Operations({ frame, operations }: Props) {
    return (
        <U12Frame frame={frame} section="resource-operations">
            <U12OperationsPanel base={frame.base} operations={operations} />
        </U12Frame>
    );
}
