import U12LimitsPanel from '@/components/shared/u12-limits-panel';
import U12Frame from '@/components/shared/u12-frame';
import type { U12PageProps, U12LimitsProps } from '@/components/shared/u12-types';

interface Props extends U12PageProps {
    limits: U12LimitsProps;
}

/** The resource limits screen of an application, a service, or a database. */
export default function Limits({ frame, limits }: Props) {
    return (
        <U12Frame frame={frame} section="resource-limits">
            <U12LimitsPanel base={frame.base} limits={limits} />
        </U12Frame>
    );
}
