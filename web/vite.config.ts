import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { vitePreprocess } from '@sveltejs/vite-plugin-svelte';
import { defineConfig } from 'vitest/config';
import { svelteTesting } from '@testing-library/svelte/vite';
import tailwindcss from '@tailwindcss/vite';

export default defineConfig({
	plugins: [
		tailwindcss(),
		sveltekit({
			preprocess: vitePreprocess(),
			adapter: adapter({
				pages: 'build',
				assets: 'build',
				fallback: 'index.html',
				precompress: false,
				strict: true
			}),
			paths: {
				base: ''
			}
		}),
		svelteTesting()
	],
	server: {
		fs: {
			// `web/` is its own npm package, so Vite's file allowlist stops at it.
			// The branch-scope drift test imports `internal/api/openapi.yaml?raw`
			// to check the client's allowlist against the spec, and the enum
			// option test imports `internal/domain/enums.go?raw` to check the
			// life event types against the server's, so those two sibling
			// directories are opened up — and nothing else.
			allow: ['.', '../internal/api', '../internal/domain']
		}
	},
	test: {
		include: ['src/**/*.{test,spec}.{js,ts}'],
		environment: 'jsdom',
		globals: true,
		// Vitest blanks CSS by default, `?raw` imports included; the high-contrast
		// test reads app.css as text.
		css: { include: [/\/src\/app\.css/] },
		setupFiles: ['./src/lib/test/setup.ts']
	}
});
