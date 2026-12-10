import U12HealthPanel from '@/components/shared/u12-health-panel';
import U12Frame from '@/components/shared/u12-frame';
import type { U12PageProps, U12HealthProps } from '@/components/shared/u12-types';

interface Props extends U12PageProps {
    health: U12HealthProps;
}

/** The healthcheck screen of an application, a service, or a database. */
export default function Health({ frame, health }: Props) {
    return (
        <U12Frame frame={frame} section="healthcheck">
            <U12HealthPanel base={frame.base} health={health} />
        </U12Frame>
    );
}
