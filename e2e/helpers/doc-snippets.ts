import { spawn, type ChildProcess } from 'node:child_process';
import { once } from 'node:events';
import { readFile } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

// The parser is shared with `make docs-snippets-check`, so the spec that runs a
// page's commands and the check that type-checks its code read the same blocks.
import { e2eSnippets, parseSnippets, unverifiedSnippets } from '../../docs/scripts/snippets.mjs';

export const repoDir = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..');

// A documentation page whose command blocks a spec runs for real.
//
// A block is taken by the id its `<!-- snippet: e2e <id> -->` comment gives it.
// `unused()` is what keeps the page and the spec together in both directions:
// a spec that asks for an id the page lost fails at `block()`, and a block the
// page gained without a spec running it fails the spec's last assertion.
export interface DocPage {
	block: (id: string) => string;
	unused: () => string[];
}

export async function loadDocPage(repoRelativePath: string): Promise<DocPage> {
	const snippets = parseSnippets(await readFile(join(repoDir, repoRelativePath), 'utf8'));
	const problems = unverifiedSnippets(snippets);
	if (problems.length > 0) throw new Error(`${repoRelativePath}:\n${problems.join('\n')}`);
	const blocks = e2eSnippets(snippets);
	const used = new Set<string>();
	return {
		block: (id) => {
			const snippet = blocks.get(id);
			if (!snippet) throw new Error(`${repoRelativePath} has no block marked "snippet: e2e ${id}"`);
			used.add(id);
			return snippet.code;
		},
		unused: () => [...blocks.keys()].filter((id) => !used.has(id))
	};
}

export interface ShellOptions {
	cwd: string;
	// Added to the spec's own environment, the way a reader's terminal already
	// holds the values an earlier step printed.
	env?: Record<string, string>;
}

// Runs a block the way a reader does: pasted into bash. `-e` stops at the first
// failing command, which a reader would notice and the spec must not miss.
export async function sh(code: string, options: ShellOptions): Promise<string> {
	const child = spawn('bash', ['-e', '-c', code], {
		cwd: options.cwd,
		env: { ...process.env, ...options.env },
		stdio: ['ignore', 'pipe', 'pipe']
	});
	let stdout = '';
	let stderr = '';
	child.stdout?.on('data', (chunk: Buffer) => (stdout += chunk.toString()));
	child.stderr?.on('data', (chunk: Buffer) => (stderr += chunk.toString()));
	const [exitCode] = (await once(child, 'close')) as [number | null];
	if (exitCode !== 0) {
		throw new Error(`the block exited ${exitCode}:\n${code}\n--- stdout\n${stdout}\n--- stderr\n${stderr}`);
	}
	return stdout;
}

export interface BackgroundShell {
	// Everything the block has printed so far, both streams.
	output: () => string;
	stop: () => Promise<void>;
}

// Starts a block that does not return, such as one that ends by starting a
// server, and resolves once it has printed `ready`. The block runs in its own
// process group, so stopping it also stops whatever it started.
export async function shBackground(code: string, options: ShellOptions & { ready: RegExp }): Promise<BackgroundShell> {
	const child: ChildProcess = spawn('bash', ['-e', '-c', code], {
		cwd: options.cwd,
		env: { ...process.env, ...options.env },
		stdio: ['ignore', 'pipe', 'pipe'],
		detached: true
	});
	let output = '';
	child.stdout?.on('data', (chunk: Buffer) => (output += chunk.toString()));
	child.stderr?.on('data', (chunk: Buffer) => (output += chunk.toString()));

	const stop = async (): Promise<void> => {
		if (child.exitCode !== null || child.signalCode !== null || child.pid === undefined) return;
		const exited = once(child, 'exit');
		const signal = (name: NodeJS.Signals): void => {
			try {
				process.kill(-child.pid!, name);
			} catch {
				// The group is already gone.
			}
		};
		signal('SIGTERM');
		let timer: ReturnType<typeof setTimeout> | undefined;
		await Promise.race([exited, new Promise((resolveDelay) => (timer = setTimeout(resolveDelay, 5_000)))]);
		if (timer) clearTimeout(timer);
		if (child.exitCode === null && child.signalCode === null) signal('SIGKILL');
	};

	const deadline = Date.now() + 120_000;
	while (!options.ready.test(output)) {
		if (child.exitCode !== null) throw new Error(`the block exited ${child.exitCode} before it was ready:\n${code}\n--- output\n${output}`);
		if (Date.now() > deadline) {
			await stop();
			throw new Error(`the block did not print ${options.ready} in two minutes:\n${code}\n--- output\n${output}`);
		}
		await new Promise((resolveDelay) => setTimeout(resolveDelay, 100));
	}
	return { output: () => output, stop };
}
