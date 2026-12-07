import inertia from '@inertiajs/vite';
import tailwindcss from '@tailwindcss/vite';
import { wgslVitePlugin } from '@vgpu/wgsl/loader-vite';
import react from '@vitejs/plugin-react';
import laravel from 'laravel-vite-plugin';
import { defineConfig, lazyPlugins } from 'vite-plus';

// Read from the process environment so Docker Compose can set the published
// port and a browser-reachable host without writing .env.
const viteHost = (process.env.VITE_HOST || 'localhost').trim();
const viteHmrHost = (process.env.VITE_HMR_HOST || viteHost).trim();
const vitePort = Number(process.env.VITE_PORT || 5173);
const viteProtocol = (process.env.VITE_PROTOCOL || 'http').trim();

export default defineConfig({
    lint: {
        ignorePatterns: ['public/**', 'bootstrap/ssr/**', 'storage/**'],
        options: { denyWarnings: true, typeAware: true, typeCheck: true },
    },
    fmt: {
        printWidth: 120,
        tabWidth: 4,
        singleQuote: true,
        ignorePatterns: ['**/*.md', 'resources/views/**'],
    },
    plugins: lazyPlugins(() => [
        laravel({
            input: ['resources/css/app.css', 'resources/js/app.tsx'],
            refresh: false,
            detectTls: false,
        }),
        inertia(),
        react(),
        tailwindcss(),
        wgslVitePlugin(),
    ]),
    server: {
        host: '0.0.0.0',
        port: vitePort,
        strictPort: true,
        allowedHosts: true,
        cors: true,
        origin: `${viteProtocol}://${viteHost}:${vitePort}`,
        hmr: {
            host: viteHmrHost,
            clientPort: vitePort,
            protocol: viteProtocol === 'https' ? 'wss' : 'ws',
        },
        watch: { ignored: ['**/storage/**'] },
    },
});
