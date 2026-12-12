import { useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { setCanvasTeam } from '@/components/deploy-canvas/api';
import { DeployCanvas as Canvas } from '@/components/deploy-canvas/DeployCanvas';
import { configureCanvas } from '@/components/deploy-canvas/flow';
import { resetLists } from '@/components/deploy-canvas/lists';

interface DeployCanvasProps {
    shell: Shell;
    teamId: number;
    canAddProjects: boolean;
    serviceTemplates: Array<[string, string]>;
    resourceLogos: Record<string, string>;
    serviceLogos: Record<string, [string, string]>;
}

/** The deploy canvas of App\Livewire\DeployCanvas: a full-screen canvas that builds Start, Server, source and settings steps and runs them through the canvas API with the browser session. */
export default function DeployCanvas({
    shell,
    teamId,
    canAddProjects,
    serviceTemplates,
    resourceLogos,
    serviceLogos,
}: DeployCanvasProps) {
    // The team that owned the page when it opened: the canvas API calls use it, not the session team.
    useState(() => {
        setCanvasTeam(teamId);
        configureCanvas({ serviceTemplates, resourceLogos, serviceLogos });
        resetLists();

        return null;
    });

    return (
        <AppShell shell={shell} title="Deploy canvas" fullBleed>
            <Canvas canAdd={canAddProjects} />
        </AppShell>
    );
}
