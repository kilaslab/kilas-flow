#!/usr/bin/env node
// Looks up every locked dependency in the OSV database and fails where a version without
// the fault exists. One that nobody has fixed yet is listed and fails nothing, and so is
// one that osv-scanner.toml accepts with a reason and an end date.
//
//   node scripts/known-faults.mjs              what ships; the rest is listed
//   node scripts/known-faults.mjs --all        what ships and what only builds and tests it
//   node scripts/known-faults.mjs --image f    the image in a file that `docker save` wrote
//
// Needs osv-scanner (see `make known-faults`). KILASFLOW_OSV_FLAGS adds flags of its own,
// such as --offline-vulnerabilities.
import { spawnSync } from 'node:child_process';
import { appendFileSync, existsSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('..', import.meta.url));

// A lockfile in one of these holds what people get. In the npm ones, development tools are
// told apart by the scanner; the vendored code is added by vendored().
const SHIPS = ['go.mod', 'third_party/goja/go.mod', 'web', 'sdk', 'sdk-react', 'sdk-vue', 'sdk-svelte', 'sdk-chat'];
const ONLY_HERE = ['docs', 'e2e', 'examples/nextjs', 'examples/sveltekit'];

const lockfile = (path) => (path.endsWith('go.mod') ? path : `${path}/pnpm-lock.yaml`);

// vendored reads the npm packages that third_party holds a copy of from their PROVENANCE.md.
export function vendored(read) {
	const packages = [];
	for (const text of read) {
		const name = text.match(/^\| Package \| `([^`]+)` \(npm\)/m)?.[1];
		const version = text.match(/^\| Version \| `([^`]+)`/m)?.[1];
		if (name && version) packages.push({ package: { name, version, ecosystem: 'npm' } });
	}
	return packages;
}

// fixedIn is the versions of the package in which a fault is gone.
export function fixedIn(pkg, fault) {
	const affected = (fault.affected ?? []).filter((entry) => entry.package?.ecosystem === pkg.ecosystem);
	const named = affected.filter((entry) => entry.package.name === pkg.name);
	const versions = (named.length > 0 ? named : affected)
		.flatMap((entry) => entry.ranges ?? [])
		.filter((range) => range.type !== 'GIT')
		.flatMap((range) => range.events ?? [])
		.map((event) => event.fixed)
		.filter(Boolean);
	return [...new Set(versions)];
}

// faultsOf is one line for each fault of each package in what the scanner answered. fails
// says which of them have to be dealt with now.
export function faultsOf(results, { all = false, shipsFrom = () => true } = {}) {
	const lines = [];
	for (const result of results ?? []) {
		for (const entry of result.packages ?? []) {
			const tool = (entry.dependency_groups ?? []).includes('dev') || !shipsFrom(result.source?.path ?? '');
			for (const group of entry.groups ?? []) {
				const fault = (entry.vulnerabilities ?? []).find((one) => group.ids.includes(one.id));
				const fixed = fault ? fixedIn(entry.package, fault) : [];
				lines.push({
					source: result.source?.path ?? '',
					name: entry.package.name,
					version: entry.package.version,
					id: [...new Set([...(group.aliases ?? []), ...group.ids])].find((id) => id.startsWith('CVE-')) ?? group.ids[0],
					severity: group.max_severity || '?',
					summary: fault?.summary ?? '',
					fixed,
					tool,
					fails: fixed.length > 0 && (all || !tool),
				});
			}
		}
	}
	// A source package of a distribution stands for each package made of it.
	const key = (line) => [line.source, line.name, line.version, line.id].join(' ');
	const seen = new Map(lines.map((line) => [key(line), line]));
	return [...seen.values()].sort(
		(a, b) => Number(b.fails) - Number(a.fails) || (Number(b.severity) || 0) - (Number(a.severity) || 0) || a.name.localeCompare(b.name)
	);
}

function scan(args) {
	const flags = (process.env.KILASFLOW_OSV_FLAGS ?? '').split(' ').filter(Boolean);
	const command = ['scan', ...args, '--format', 'json', '--config', join(root, 'osv-scanner.toml'), ...flags];
	// 0 is none, 1 some, and anything else that it could not look: the database is asked
	// over the network.
	for (let attempt = 1; ; attempt++) {
		const run = spawnSync('osv-scanner', command, { cwd: root, encoding: 'utf8', maxBuffer: 1 << 30 });
		if (run.error) throw run.error;
		if (run.status === 0 || run.status === 1) return JSON.parse(run.stdout).results;
		if (attempt === 3) throw new Error(`osv-scanner ended with ${run.status}:\n${run.stderr}`);
		spawnSync('sleep', [String(attempt * 10)]);
	}
}

function scanLockfiles(all) {
	const scratch = mkdtempSync(join(tmpdir(), 'known-faults-'));
	try {
		const copies = join(scratch, 'osv-scanner.json');
		const read = readdirSync(join(root, 'third_party'))
			.map((name) => join(root, 'third_party', name, 'PROVENANCE.md'))
			.filter((path) => existsSync(path))
			.map((path) => readFileSync(path, 'utf8'));
		writeFileSync(copies, JSON.stringify({ results: [{ packages: vendored(read) }] }));
		const paths = [...SHIPS, ...ONLY_HERE].map(lockfile);
		const results = scan(['source', ...paths.flatMap((path) => ['--lockfile', join(root, path)]), '--lockfile', `osv-scanner:${copies}`]);
		const others = ONLY_HERE.map((path) => join(root, lockfile(path)));
		return faultsOf(results, { all, shipsFrom: (path) => !others.includes(path) });
	} finally {
		rmSync(scratch, { recursive: true, force: true });
	}
}

function report(title, faults) {
	const rows = faults.map((fault) => {
		const why = fault.fails ? 'fix it' : fault.fixed.length > 0 ? 'not shipped' : 'no fix yet';
		const where = relative(root, fault.source) || fault.source;
		return `| ${why} | ${fault.name} ${fault.version} | ${fault.id} | ${fault.severity} | ${fault.fixed.join(', ') || '-'} | ${where} | ${fault.summary.replaceAll('|', '/').slice(0, 90)} |`;
	});
	const failing = faults.filter((fault) => fault.fails).length;
	const text = [
		`### ${title}: ${failing === 0 ? 'nothing to fix' : `${failing} to fix`}`,
		'',
		...(rows.length > 0 ? ['| | Package | Fault | CVSS | Fixed in | Where | |', '| --- | --- | --- | --- | --- | --- | --- |', ...rows, ''] : []),
	].join('\n');
	console.log(text);
	if (process.env.GITHUB_STEP_SUMMARY) appendFileSync(process.env.GITHUB_STEP_SUMMARY, `${text}\n`);
	if (failing > 0) {
		console.error('Move to a version without the fault. Where that has to wait, osv-scanner.toml takes it with a reason and a date.');
		process.exitCode = 1;
	}
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
	const args = process.argv.slice(2);
	const image = args.indexOf('--image');
	if (image >= 0) {
		report(args[image + 1], faultsOf(scan(['image', '--archive', args[image + 1]])));
	} else {
		const all = args.includes('--all');
		report(all ? 'Known faults in all dependencies' : 'Known faults in what ships', scanLockfiles(all));
	}
}
