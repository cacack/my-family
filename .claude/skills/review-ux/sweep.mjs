// UX review sweep (see SKILL.md): screenshot routes at phone and desktop width and report
// sideways overflow, console errors and failed requests. Uses the project's Playwright.
//   node .claude/skills/review-ux/sweep.mjs <outDir> /route [/route ...]
// BASE_URL defaults to http://127.0.0.1:8282. Run from the repository root.
import { createRequire } from 'node:module';
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';

const require = createRequire(join(process.cwd(), 'web', 'package.json'));
const { chromium } = require('playwright');

const [outDir, ...routes] = process.argv.slice(2);
if (!outDir || routes.length === 0) {
	console.error('usage: node .claude/skills/review-ux/sweep.mjs <outDir> /route [/route ...]');
	process.exit(2);
}
const base = process.env.BASE_URL ?? 'http://127.0.0.1:8282';
const widths = [390, 1280];
mkdirSync(outDir, { recursive: true });

const browser = await chromium.launch();
let problems = 0;
for (const width of widths) {
	const page = await browser.newPage({ viewport: { width, height: 900 } });
	const errors = [];
	page.on('console', (m) => m.type() === 'error' && errors.push(`console: ${m.text()}`));
	page.on('pageerror', (e) => errors.push(`pageerror: ${e.message}`));
	page.on('requestfailed', (r) => errors.push(`request failed: ${r.url()}`));
	page.on('response', (r) => r.status() >= 500 && errors.push(`${r.status()}: ${r.url()}`));
	for (const route of routes) {
		errors.length = 0;
		await page.goto(base + route);
		await page.waitForLoadState('networkidle');
		const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
		const file = join(outDir, `${width}${route.replace(/[^a-z0-9]+/gi, '_')}.png`);
		await page.screenshot({ path: file, fullPage: true });
		const bad = overflow > 0 || errors.length > 0;
		if (bad) problems++;
		console.log(`${bad ? 'FAIL' : 'ok  '} ${width}px ${route} -> ${file}`);
		if (overflow > 0) console.log(`     sideways overflow: ${overflow}px`);
		for (const e of errors) console.log(`     ${e}`);
	}
	await page.close();
}
await browser.close();
process.exit(problems ? 1 : 0);
