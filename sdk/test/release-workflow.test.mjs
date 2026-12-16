/**
 * The release workflow, as tests.
 *
 * `release.yml` is the only place a real `npm publish` runs, and its prose
 * comments name the very tokens the rules are about (`id-token: write`,
 * `npm publish --dry-run`, `--provenance`, `${{ github.ref_name }}`). Matching
 * that text would pass or fail for the wrong reason, so this file parses the
 * YAML with the `yaml` package and asserts over the parsed structure.
 *
 * The rules enforced here are the ones a reviewer cannot hold in their head
 * across two jobs: an sdk tag must not start the image publisher, the publish
 * step must be the only one holding a tag and a token, and the workflow must
 * run the same gates `make sdk-release-check` runs, in the same order — so the
 * laptop command and the pipeline cannot drift apart.
 *
 * `ci.yml` is parsed too, for the half of that same recipe its sdk job runs and
 * the one target it leaves to the drift job, because "CI and the recipe agree"
 * is otherwise a claim in a ticket that nothing checks.
 */
import { readFile } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';
import { parse } from 'yaml';

const sdkDir = join(dirname(fileURLToPath(import.meta.url)), '..');
const repoDir = join(sdkDir, '..');

const workflow = parse(await readFile(join(repoDir, '.github', 'workflows', 'release.yml'), 'utf8'));
const ciWorkflow = parse(await readFile(join(repoDir, '.github', 'workflows', 'ci.yml'), 'utf8'));
const makefile = await readFile(join(repoDir, 'Makefile'), 'utf8');

// YAML 1.1 would read the `on:` key as a boolean; the `yaml` package's default
// core schema keeps it a string, but resolve either spelling so the test states
// its intent rather than the parser's version.
const triggers = (workflow.on ?? workflow[true])?.push?.tags ?? [];
const jobs = workflow.jobs;

// Every `run:` string in the file, with the job and step it belongs to, so a
// test can ask "is there a publish anywhere" rather than "is there one in the
// step I already know about".
function runSteps() {
	const steps = [];
	for (const [job, jobDefinition] of Object.entries(jobs)) {
		for (const step of jobDefinition.steps ?? []) {
			if (typeof step.run === 'string') steps.push({ job, step, run: step.run });
		}
	}
	return steps;
}

// The tab-indented recipe lines of a Make target, which is what `make` executes.
function recipeLines(target) {
	const lines = makefile.split('\n');
	const start = lines.findIndex((line) => line.startsWith(`${target}:`));
	if (start === -1) throw new Error(`no ${target} target in the Makefile`);
	const recipe = [];
	for (let i = start + 1; i < lines.length; i += 1) {
		if (!lines[i].startsWith('\t')) break;
		recipe.push(lines[i]);
	}
	return recipe;
}

// The `$(MAKE) <target>` names a recipe runs: the list a workflow has to agree
// with, shared by the release and CI parity tests below.
function recipeTargets(target) {
	return recipeLines(target)
		.map((line) => (line.match(/\$\(MAKE\)\s+(\S+)/) ?? [])[1])
		.filter(Boolean);
}

// The npm publish jobs, by job id, with the directory each publishes from and
// the tag namespace that gates it. The wrappers mirror the sdk job; the tests
// below hold every one of them to the same rules rather than the sdk job alone.
const publishJobs = {
	sdk: { dir: 'sdk', prefix: 'sdk-v', recipe: 'sdk-release-check' },
	'flow-react': { dir: 'sdk-react', prefix: 'flow-react-v', recipe: 'flow-react-release-check' },
	'flow-vue': { dir: 'sdk-vue', prefix: 'flow-vue-v', recipe: 'flow-vue-release-check' },
	'flow-svelte': { dir: 'sdk-svelte', prefix: 'flow-svelte-v', recipe: 'flow-svelte-release-check' }
};
const wrapperJobs = ['flow-react', 'flow-vue', 'flow-svelte'];

describe('release workflow triggers', () => {
	it('triggers on exactly the image, SDK and three wrapper tag namespaces', () => {
		expect([...triggers].sort()).toEqual(['flow-react-v*', 'flow-svelte-v*', 'flow-vue-v*', 'sdk-v*', 'v*']);
	});

	it('every trigger is the namespace of exactly one job, and no namespace is a prefix of another', () => {
		const prefixes = ['v', ...Object.values(publishJobs).map(({ prefix }) => prefix)];
		expect(triggers.map((tag) => tag.replace(/\*$/, '')).sort()).toEqual([...prefixes].sort());
		for (const a of prefixes) {
			for (const b of prefixes) {
				if (a !== b) expect(b.startsWith(a), `${b} starts with ${a}`).toBe(false);
			}
		}
	});
});

describe('release workflow jobs', () => {
	it('the image job only runs for v* tags', () => {
		expect(jobs.image.if).toBe("startsWith(github.ref, 'refs/tags/v')");
	});

	it('the sdk job only runs for sdk-v* tags', () => {
		expect(jobs.sdk.if).toBe("startsWith(github.ref, 'refs/tags/sdk-v')");
	});

	it('the sdk job holds id-token: write and never contents: write or packages: write', () => {
		const permissions = jobs.sdk.permissions;
		expect(permissions['id-token']).toBe('write');
		expect(permissions.contents).toBe('read');
		expect(permissions.packages).toBeUndefined();
	});

	it.each(wrapperJobs)('the %s job exists and only runs for its own tag namespace', (job) => {
		expect(jobs[job], `release.yml has no ${job} job`).toBeDefined();
		expect(jobs[job].if).toBe(`startsWith(github.ref, 'refs/tags/${publishJobs[job].prefix}')`);
	});

	it.each(wrapperJobs)('the %s job holds exactly the sdk job\'s permissions, environment and runner', (job) => {
		expect(jobs[job].permissions).toEqual(jobs.sdk.permissions);
		expect(jobs[job].environment).toEqual(jobs.sdk.environment);
		expect(jobs[job]['runs-on']).toBe(jobs.sdk['runs-on']);
	});

	it.each(wrapperJobs)('the %s job checks out without credentials and builds without the pnpm cache', (job) => {
		const steps = jobs[job].steps;
		const checkout = steps.find((step) => String(step.uses ?? '').startsWith('actions/checkout@'));
		expect(checkout?.with?.['persist-credentials']).toBe(false);
		const toolchain = steps.find((step) => step.uses === './.github/actions/js-toolchain');
		expect(toolchain?.with?.cache).toBe('');
	});

	it('every third-party action is pinned to a 40-hex SHA', () => {
		const uses = [];
		for (const jobDefinition of Object.values(jobs)) {
			for (const step of jobDefinition.steps ?? []) {
				if (typeof step.uses === 'string') uses.push(step.uses);
			}
		}
		// Non-vacuous: there really are third-party actions to pin.
		expect(uses.some((use) => !use.startsWith('./'))).toBe(true);
		for (const use of uses) {
			if (use.startsWith('./')) continue;
			expect(use).toMatch(/@[0-9a-f]{40}$/);
		}
	});
});

describe('release workflow publish step', () => {
	// Every `npm publish` that is not a dry run, with the job it sits in.
	function publishers() {
		return runSteps().filter(({ run }) => /npm publish/.test(run) && !/--dry-run/.test(run));
	}

	it('there is exactly one non-dry-run npm publish per publish job, and none elsewhere', () => {
		const found = publishers();
		expect(found.map(({ job }) => job).sort()).toEqual(Object.keys(publishJobs).sort());
	});

	it.each(Object.keys(publishJobs))(
		'the %s publish runs in its package directory with --provenance and a --tag from the release facts step',
		(job) => {
			const publish = publishers().find((entry) => entry.job === job).step;
			expect(publish['working-directory']).toBe(publishJobs[job].dir);
			expect(publish.run).toContain('--provenance');
			expect(publish.run).toContain('--access public');
			expect(publish.run).toMatch(/--tag\s+"\$DIST_TAG"/);
			expect(publish.env.DIST_TAG).toBe('${{ steps.release.outputs.dist_tag }}');
		}
	);

	it('the wrapper publish steps run the sdk job\'s publish script verbatim', () => {
		const script = (job) => publishers().find((entry) => entry.job === job).step.run;
		for (const job of wrapperJobs) expect(script(job)).toBe(script('sdk'));
	});

	it('NPM_TOKEN appears only in the env of the publish steps', () => {
		const carrying = [];
		for (const [job, jobDefinition] of Object.entries(jobs)) {
			for (const step of jobDefinition.steps ?? []) {
				if (JSON.stringify(step).includes('NPM_TOKEN')) carrying.push({ job, step });
			}
		}
		expect(carrying.map(({ job }) => job).sort()).toEqual(Object.keys(publishJobs).sort());
		for (const { step } of carrying) {
			expect(step.env.NPM_TOKEN).toBe('${{ secrets.NPM_TOKEN }}');
			expect(step.run).toMatch(/npm publish/);
		}
	});

	it('the tag reaches shell steps through env, never interpolated into a run line', () => {
		for (const { job, run } of runSteps()) {
			expect(run, `${job} interpolates github.ref_name into a run line`).not.toContain('github.ref_name');
		}
		// Non-vacuous: the tag is passed, just through env.
		expect(JSON.stringify(jobs)).toContain('github.ref_name');
	});
});

/**
 * The wrapper jobs' own gates: the release facts pinned to their package, the
 * registry check that the SDK they were tested against is out, and the make
 * targets of their release recipe, in order, before the publish.
 */
describe.each(wrapperJobs)('release workflow %s job steps', (job) => {
	const steps = jobs[job]?.steps ?? [];
	const runs = steps.map((step) => (step.run ?? '').trim());
	const publishIndex = runs.findIndex((run) => /npm publish/.test(run));

	it('runs the release facts for its own package and feeds the publish dist-tag from them', () => {
		const facts = steps.find((step) => step.id === 'release');
		expect(facts, `${job} has no step with id release`).toBeDefined();
		expect(facts.run).toBe(`node sdk/scripts/release.mjs facts "$WRAPPER_TAG" ${job} >> "$GITHUB_OUTPUT"`);
		expect(facts.env.WRAPPER_TAG).toBe('${{ github.ref_name }}');
	});

	it('checks npm-version and that the SDK peer is published, before any publish', () => {
		for (const command of ['node sdk/scripts/release.mjs npm-version', 'node sdk/scripts/release.mjs sdk-published']) {
			const index = runs.indexOf(command);
			expect(index, `${job} does not run ${command}`).toBeGreaterThan(-1);
			expect(index).toBeLessThan(publishIndex);
		}
	});

	it('installs the SDK and its own dependencies before any gate', () => {
		const installs = steps
			.map((step, index) => ({ index, dir: step['working-directory'], run: (step.run ?? '').trim() }))
			.filter(({ run }) => run === 'pnpm install --frozen-lockfile');
		expect(installs.map(({ dir }) => dir)).toEqual(['sdk', publishJobs[job].dir]);
		const firstGate = runs.findIndex((run) => run.startsWith('make ') || run.startsWith('node sdk/scripts/release.mjs'));
		expect(firstGate).toBeGreaterThan(installs.at(-1).index);
	});

	it(`runs exactly the make targets that its release recipe names, in the same order, before publishing`, () => {
		const expected = recipeTargets(publishJobs[job].recipe);
		expect(expected).toContain(`${job}-package-check`);
		expect(expected).toContain(`${job}-check`);
		const makeSteps = runs
			.map((run, index) => ({ run, index }))
			.filter(({ run }) => run.startsWith('make '));
		expect(makeSteps.map(({ run }) => run.replace(/^make\s+/, ''))).toEqual(expected);
		for (const { index } of makeSteps) expect(index).toBeLessThan(publishIndex);
	});

	it('publishes last', () => {
		expect(publishIndex).toBe(steps.length - 1);
	});
});

describe('release workflow sdk job steps', () => {
	const sdkSteps = jobs.sdk.steps ?? [];
	const installIndex = sdkSteps.findIndex((step) => /pnpm install/.test(step.run ?? ''));

	// The steps that gate the release, publish it, or read the release facts —
	// the only ones that need the dependencies. Asserted in both directions
	// below: nothing before the install is one of these, and everything after
	// it is.
	const isGateStep = (run) =>
		/^make \S+$/.test(run) || /^node sdk\/scripts\/release\.mjs \S/.test(run) || /npm publish/.test(run);

	it('installs dependencies before anything else runs', () => {
		expect(installIndex).toBeGreaterThan(-1);
		// The install is only "before anything else" if no gate, release CLI or
		// publish step precedes it. The sibling below slices from after this
		// index, so without this assertion the install could move to the end of
		// the job — putting every gate, and the publish whose `prepack` runs
		// `tsc`, behind an install that no longer precedes them — and both
		// tests would still pass.
		const before = sdkSteps
			.slice(0, installIndex)
			.map((step) => (step.run ?? '').trim())
			.filter((run) => isGateStep(run));
		expect(before, 'steps that run before the SDK dependencies are installed').toEqual([]);
	});

	it('after the install step, every step is a make target, the release CLI or the publish', () => {
		expect(installIndex).toBeGreaterThan(-1);
		for (const step of sdkSteps.slice(installIndex + 1)) {
			const run = (step.run ?? '').trim();
			expect(isGateStep(run), `unexpected sdk-job step after install: ${JSON.stringify(step)}`).toBe(true);
		}
	});

	it('runs exactly the make targets that sdk-release-check names, in the same order', () => {
		const expected = recipeTargets('sdk-release-check');
		// Non-vacuous: the Makefile really does name targets.
		expect(expected.length).toBeGreaterThan(3);
		const actual = sdkSteps
			.map((step) => (step.run ?? '').trim())
			.filter((run) => run.startsWith('make '))
			.map((run) => run.replace(/^make\s+/, ''));
		expect(actual).toEqual(expected);
	});
});

/**
 * The same recipe, as CI runs it. `ci.yml` splits the gate on purpose: its sdk
 * job runs every target except `generate-types-check` — the one that needs a
 * binary built from this tree — which the drift job runs with the Go toolchain
 * it already has. Both halves are pinned so the split stays deliberate and no
 * target can be wired into one workflow only.
 */
describe('ci workflow sdk job', () => {
	const sdkJobRuns = (ciWorkflow.jobs.sdk.steps ?? []).map((step) => (step.run ?? '').trim());
	const allCiRuns = Object.values(ciWorkflow.jobs).flatMap((job) =>
		(job.steps ?? []).map((step) => (step.run ?? '').trim())
	);

	it('runs the sdk-release-check recipe minus generate-types-check, in the same order', () => {
		const expected = recipeTargets('sdk-release-check').filter((target) => target !== 'generate-types-check');
		// Non-vacuous: the recipe names targets, and the filter removed one.
		expect(expected.length).toBeGreaterThan(3);
		expect(recipeTargets('sdk-release-check')).toContain('generate-types-check');
		const actual = sdkJobRuns.filter((run) => run.startsWith('make ')).map((run) => run.replace(/^make\s+/, ''));
		expect(actual).toEqual(expected);
	});

	it('runs every recipe target somewhere, so the one the sdk job skips is still gated', () => {
		const absent = recipeTargets('sdk-release-check').filter((target) => !allCiRuns.includes(`make ${target}`));
		expect(absent, `recipe targets no CI job runs: ${absent.join(', ')}`).toEqual([]);
	});
});

/**
 * The wrappers' release recipes, as CI runs them. The wrappers job must reach
 * every target of both recipes, directly or through a target it runs (the
 * prerequisites and `$(MAKE)` lines of `wrappers-check`), so that nothing a
 * wrapper release gates on is first exercised by the release itself.
 */
describe('ci workflow wrappers job', () => {
	// A target, its prerequisites and the `$(MAKE)` targets of its recipe, recursively.
	function reach(target, seen = new Set()) {
		if (seen.has(target)) return seen;
		seen.add(target);
		const header = makefile.split('\n').find((line) => line.startsWith(`${target}:`));
		if (!header) return seen;
		const prerequisites = header.replace(/^[^:]+:/, '').replace(/##.*$/, '').trim().split(/\s+/).filter(Boolean);
		for (const next of [...prerequisites, ...recipeTargets(target)]) reach(next, seen);
		return seen;
	}

	const wrapperJobRuns = (ciWorkflow.jobs.wrappers?.steps ?? [])
		.map((step) => (step.run ?? '').trim())
		.filter((run) => run.startsWith('make '))
		.map((run) => run.replace(/^make\s+/, ''));
	const reached = new Set(wrapperJobRuns.flatMap((target) => [...reach(target)]));

	it.each(['flow-react-release-check', 'flow-vue-release-check', 'flow-svelte-release-check'])('reaches every target of %s', (recipe) => {
		const targets = recipeTargets(recipe);
		expect(targets.length).toBeGreaterThan(2);
		const missing = targets.filter((target) => !reached.has(target));
		expect(missing, `${recipe} targets the CI wrappers job never runs`).toEqual([]);
	});
});
