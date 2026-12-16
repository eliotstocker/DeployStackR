import path from 'node:path';
import {fileURLToPath} from 'node:url';
import {svelte} from '@sveltejs/vite-plugin-svelte';
import {defineConfig, loadEnv} from 'vite';

const __dirname = path.dirname(fileURLToPath(import.meta.url));

// https://vite.dev/config/
export default defineConfig(({mode}) => {
    const env = loadEnv(mode, __dirname, 'VITE_');
    const isDemo = env.VITE_DEMO_MODE === 'true' || process.env.VITE_DEMO_MODE === 'true';

    return {
        plugins: [svelte()],
        resolve: isDemo
            ? {
                alias: [
                    {
                        find: /^(?:\.\.?\/)+lib\/api(?:\.ts)?$/,
                        replacement: path.resolve(__dirname, 'src/lib/demoBackend.ts')
                    }
                ]
            }
            : undefined,
        server: {
            port: 5173,
            proxy: {
                '/api': {
                    target: 'http://127.0.0.1:8080',
                    changeOrigin: true,
                    xfwd: true
                },
                '/badge': {
                    target: 'http://127.0.0.1:8080',
                    changeOrigin: true
                }
            }
        }
    };
});
