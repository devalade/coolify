import '../css/app.css';
import { createInertiaApp } from '@inertiajs/react';

import { applyAppearance } from '@/lib/appearance';

applyAppearance();

void createInertiaApp({
    serverHead: true,
    progress: {
        color: '#F53003',
    },
});
