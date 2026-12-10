import U12TasksPanel from '@/components/shared/u12-tasks-panel';
import U12Frame from '@/components/shared/u12-frame';
import type { U12PageProps, U12TasksProps } from '@/components/shared/u12-types';

interface Props extends U12PageProps {
    tasks: U12TasksProps;
}

/** The scheduled tasks screen of an application, a service, or a database. */
export default function ScheduledTasks({ frame, tasks }: Props) {
    return (
        <U12Frame frame={frame} section="scheduled-tasks">
            <U12TasksPanel base={frame.base} tasks={tasks} />
        </U12Frame>
    );
}
