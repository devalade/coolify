import { Form } from '@inertiajs/react';
import { FolderKanban, Plus } from 'lucide-react';
import { useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { Button } from '@/components/ui/button';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';

import { U03Field, U03PageHeader, U03ProjectTile } from './parts';
import type { U03ProjectCard } from './types';

interface ProjectsProps {
    shell: Shell;
    canCreate: boolean;
    projects: U03ProjectCard[];
}

export default function Projects({ shell, canCreate, projects }: ProjectsProps) {
    const [creating, setCreating] = useState(false);

    return (
        <AppShell shell={shell} title="Projects">
            <U03PageHeader
                title="Projects"
                summary={projects.length === 1 ? '1 project in this team' : `${projects.length} projects in this team`}
                actions={
                    canCreate ? (
                        <Button onClick={() => setCreating(true)}>
                            <Plus aria-hidden="true" className="size-3.5" />
                            New project
                        </Button>
                    ) : null
                }
            />

            {projects.length === 0 ? (
                <div className="bg-card flex min-h-40 flex-col items-center justify-center rounded-xl border border-dashed p-6 text-center">
                    <FolderKanban aria-hidden="true" className="text-muted-foreground mb-3 size-6" />
                    <p className="text-[13px] font-medium">No projects yet</p>
                    <p className="text-muted-foreground mt-1 max-w-md text-[12px]">
                        Create a project to organize your environments and resources.
                    </p>
                </div>
            ) : (
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    {projects.map((project) => (
                        <U03ProjectTile key={project.uuid} project={project} />
                    ))}
                </div>
            )}

            <Dialog open={creating} onOpenChange={setCreating}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>New Project</DialogTitle>
                        <DialogDescription>A production environment is created with the project.</DialogDescription>
                    </DialogHeader>
                    <Form
                        action="/projects"
                        method="post"
                        onSuccess={() => setCreating(false)}
                        className="flex flex-col gap-4"
                    >
                        {({ errors, processing }) => (
                            <>
                                <U03Field
                                    name="name"
                                    label="Name"
                                    placeholder="Your project name"
                                    required
                                    autoFocus
                                    error={errors.name}
                                />
                                <U03Field
                                    name="description"
                                    label="Description"
                                    placeholder="A short project description"
                                    error={errors.description}
                                />
                                <DialogFooter>
                                    <Button type="button" variant="outline" onClick={() => setCreating(false)}>
                                        Cancel
                                    </Button>
                                    <Button type="submit" disabled={processing}>
                                        Create project
                                    </Button>
                                </DialogFooter>
                            </>
                        )}
                    </Form>
                </DialogContent>
            </Dialog>
        </AppShell>
    );
}
