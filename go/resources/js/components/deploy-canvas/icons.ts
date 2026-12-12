import {
    Cloud,
    Database,
    FileCode2,
    FolderKanban,
    Globe,
    GitBranch,
    Layers,
    Play,
    Server as ServerIcon,
    SlidersHorizontal,
    Variable,
    type LucideIcon,
} from 'lucide-react';

import type { NodeType } from './flow';

/** The glyph of each step, in the style of the app's reicons. */
export const STEP_ICONS: Record<NodeType, LucideIcon> = {
    start: FolderKanban,
    server: ServerIcon,
    git: GitBranch,
    image: Cloud,
    dockerfile: FileCode2,
    service: Layers,
    database: Database,
    build: SlidersHorizontal,
    env: Variable,
    domain: Globe,
    deploy: Play,
};
