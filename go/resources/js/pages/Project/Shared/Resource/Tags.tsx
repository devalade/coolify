import U12TagsPanel from '@/components/shared/u12-tags-panel';
import U12Frame from '@/components/shared/u12-frame';
import type { U12PageProps, U12TagsProps } from '@/components/shared/u12-types';

interface Props extends U12PageProps {
    tags: U12TagsProps;
}

/** The tags screen of an application, a service, or a database. */
export default function Tags({ frame, tags }: Props) {
    return (
        <U12Frame frame={frame} section="tags">
            <U12TagsPanel base={frame.base} tags={tags} />
        </U12Frame>
    );
}
