import U12WebhooksPanel from '@/components/shared/u12-webhooks-panel';
import U12Frame from '@/components/shared/u12-frame';
import type { U12PageProps, U12WebhooksProps } from '@/components/shared/u12-types';

interface Props extends U12PageProps {
    webhooks: U12WebhooksProps;
}

/** The webhooks screen of an application, a service, or a database. */
export default function Webhooks({ frame, webhooks }: Props) {
    return (
        <U12Frame frame={frame} section="webhooks">
            <U12WebhooksPanel base={frame.base} webhooks={webhooks} />
        </U12Frame>
    );
}
