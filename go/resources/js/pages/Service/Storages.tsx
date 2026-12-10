import { AlertTriangle, Database, Grid2x2 } from 'lucide-react';

import type { Shell } from '@/components/app-shell/types';
import ServiceShell, { ServiceEmpty, ServiceSection } from '@/components/service/ServiceShell';
import type { U08Environment, U08Project, U08Service, U08StorageGroup } from '@/components/service/types';

interface StoragesProps {
    shell: Shell;
    project: U08Project;
    environment: U08Environment;
    service: U08Service;
    groups: U08StorageGroup[];
}

export default function ServiceStorages({ shell, project, environment, service, groups }: StoragesProps) {
    const total = groups.reduce((sum, group) => sum + group.volumes.length + group.files.length, 0);

    return (
        <ServiceShell shell={shell} project={project} environment={environment} service={service} active="storages">
            <div className="border-warning/30 bg-warning/10 text-warning flex items-start gap-2 rounded-lg border px-4 py-3 text-[12px] leading-5">
                <AlertTriangle aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
                <p>
                    Service volume mounts are read-only here. Edit the Docker Compose file and reload it to change
                    volumes.
                </p>
            </div>

            {total === 0 ? (
                <ServiceSection title="Persistent storage" description="Volumes and mounts of every container." flush>
                    <ServiceEmpty
                        title="No storage"
                        description="This Compose file mounts no volumes, files, or directories."
                    />
                </ServiceSection>
            ) : (
                groups.map((group) => (
                    <ServiceSection
                        key={`${group.kind}-${group.uuid}`}
                        title={group.name}
                        description={group.kind === 'database' ? 'Database volume mounts' : 'Application volume mounts'}
                        flush
                    >
                        {group.volumes.length === 0 && group.files.length === 0 ? (
                            <p className="text-muted-foreground px-4 py-3 text-[12px]">
                                No volume or mount on this container.
                            </p>
                        ) : (
                            <div className="overflow-x-auto">
                                <table className="w-full min-w-[42rem] border-collapse text-left">
                                    <thead>
                                        <tr className="text-muted-foreground border-b text-[11px] font-medium">
                                            <th scope="col" className="px-4 py-2.5 font-medium">
                                                Kind
                                            </th>
                                            <th scope="col" className="px-4 py-2.5 font-medium">
                                                Source
                                            </th>
                                            <th scope="col" className="px-4 py-2.5 font-medium">
                                                Destination
                                            </th>
                                        </tr>
                                    </thead>
                                    <tbody>
                                        {group.volumes.map((volume) => (
                                            <tr key={volume.uuid} className="border-b last:border-b-0">
                                                <td className="px-4 py-3">
                                                    <span className="flex items-center gap-2 text-[12px]">
                                                        <Database
                                                            aria-hidden="true"
                                                            className="text-muted-foreground size-3.5"
                                                        />
                                                        Volume
                                                    </span>
                                                </td>
                                                <td className="px-4 py-3 font-mono text-[11px]">{volume.name}</td>
                                                <td className="text-muted-foreground px-4 py-3 font-mono text-[11px]">
                                                    {volume.mountPath}
                                                </td>
                                            </tr>
                                        ))}
                                        {group.files.map((file) => (
                                            <tr key={file.uuid} className="border-b last:border-b-0">
                                                <td className="px-4 py-3">
                                                    <span className="flex items-center gap-2 text-[12px]">
                                                        <Grid2x2
                                                            aria-hidden="true"
                                                            className="text-muted-foreground size-3.5"
                                                        />
                                                        {file.isHostFile
                                                            ? 'Host file'
                                                            : file.isDirectory
                                                              ? 'Directory'
                                                              : 'File'}
                                                    </span>
                                                </td>
                                                <td className="px-4 py-3 font-mono text-[11px]">{file.path}</td>
                                                <td className="text-muted-foreground px-4 py-3 font-mono text-[11px]">
                                                    {file.mountPath || '-'}
                                                </td>
                                            </tr>
                                        ))}
                                    </tbody>
                                </table>
                            </div>
                        )}
                    </ServiceSection>
                ))
            )}
        </ServiceShell>
    );
}
