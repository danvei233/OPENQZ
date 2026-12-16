import { defineConfig } from 'vite';
import vue from '@vitejs/plugin-vue';
import { fileURLToPath } from 'node:url';
import { parseAdminOrigins } from './src/admin-instance-embed.mjs';

export default defineConfig(({ command }) => {
  const configuredOrigins = process.env.OPENQZ_ADMIN_ORIGIN ?? (command === 'serve'
    ? 'http://127.0.0.1:15173,http://localhost:15173,http://127.0.0.1:5173,http://localhost:5173'
    : '');
  const adminOrigins = parseAdminOrigins(configuredOrigins);
  return {
    root: fileURLToPath(new URL('.', import.meta.url)),
    base: '/',
    plugins: [vue(), {
      name: 'openqz-admin-instance-frame',
      configureServer(server) {
        server.middlewares.use((req, res, next) => {
          if (req.url?.split('?')[0] === '/admin-instance.html') {
            res.setHeader('Content-Security-Policy', `frame-ancestors 'self' ${adminOrigins.join(' ')}`.trim());
          }
          next();
        });
      },
    }],
    define: { __OPENQZ_ADMIN_ORIGINS__: JSON.stringify(adminOrigins.join(',')) },
    build: {
      rollupOptions: {
        input: {
          portal: fileURLToPath(new URL('./index.html', import.meta.url)),
          'admin-instance': fileURLToPath(new URL('./admin-instance.html', import.meta.url)),
        },
      },
    },
    resolve: { alias: { '@': fileURLToPath(new URL('./src/mmui', import.meta.url)) } },
    server: {
      host: '127.0.0.1',
      port: 5188,
      strictPort: true,
      proxy: { '/downloads/oqc': process.env.OPENQZ_DEV_API || 'http://127.0.0.1:8080', '/api': process.env.OPENQZ_DEV_API || 'http://127.0.0.1:8080' },
    },
  };
});
