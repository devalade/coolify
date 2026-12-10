import U12ServersPanel from '@/components/shared/u12-servers-panel';
import U12Frame from '@/components/shared/u12-frame';
import type { U12PageProps, U12ServersProps } from '@/components/shared/u12-types';

interface Props extends U12PageProps {
    servers: U12ServersProps;
}

/** The servers screen of an application, a service, or a database. */
export default function Servers({ frame, servers }: Props) {
    return (
        <U12Frame frame={frame} section="servers">
            <U12ServersPanel base={frame.base} servers={servers} />
        </U12Frame>
    );
}
