import assert from 'node:assert/strict';
import { test } from 'node:test';
import { faultsOf, fixedIn, vendored } from './known-faults.mjs';

const fault = (id, name, events, ecosystem = 'npm') => ({
	id,
	affected: [{ package: { ecosystem, name }, ranges: [{ type: 'SEMVER', events }] }]
});
const entry = (name, one, more = {}) => ({
	package: { name, version: '1.0.0', ecosystem: 'npm' },
	vulnerabilities: [one],
	groups: [{ ids: [one.id], aliases: [], max_severity: '7.5' }],
	...more
});
const fails = (results, options) => faultsOf(results, options).map((line) => [line.name, line.fails]);

test('a fault that a newer version fixes fails, and one without a fix does not', () => {
	const packages = [
		entry('open', fault('GHSA-1', 'open', [{ introduced: '0' }])),
		entry('fixed', fault('GHSA-2', 'fixed', [{ introduced: '0' }, { fixed: '1.0.1' }]))
	];
	assert.deepEqual(fails([{ source: { path: 'web' }, packages }]), [['fixed', true], ['open', false]]);
});

test('development tools and what does not ship fail only when all are asked for', () => {
	const packages = [entry('tool', fault('GHSA-1', 'tool', [{ fixed: '2.0.0' }]), { dependency_groups: ['dev'] })];
	assert.deepEqual(fails([{ source: { path: 'web' }, packages }]), [['tool', false]]);
	assert.deepEqual(fails([{ source: { path: 'web' }, packages }], { all: true }), [['tool', true]]);
	const docs = [{ source: { path: 'docs' }, packages: [entry('page', fault('GHSA-1', 'page', [{ fixed: '2.0.0' }]))] }];
	assert.deepEqual(fails(docs, { shipsFrom: (path) => path !== 'docs' }), [['page', false]]);
});

test('the fix is that of the package itself, in its own distribution', () => {
	const pkg = { name: 'openssl', version: '3.0', ecosystem: 'Debian:13' };
	const both = {
		affected: [
			{ package: { ecosystem: 'Debian:12', name: 'openssl' }, ranges: [{ type: 'ECOSYSTEM', events: [{ fixed: '3.0-1' }] }] },
			{ package: { ecosystem: 'Debian:13', name: 'openssl' }, ranges: [{ type: 'ECOSYSTEM', events: [{ introduced: '0' }] }] }
		]
	};
	assert.deepEqual(fixedIn(pkg, both), []);
	const commits = { affected: [{ package: { ecosystem: 'Debian:13', name: 'openssl' }, ranges: [{ type: 'GIT', events: [{ fixed: 'abc' }] }] }] };
	assert.deepEqual(fixedIn(pkg, commits), []);
});

test('the copies in third_party are looked up by what their PROVENANCE.md says', () => {
	const npm = '| Package | `lodash` (npm) |\n| Version | `4.18.1` |\n';
	assert.deepEqual(vendored([npm, '# no package\n']), [{ package: { name: 'lodash', version: '4.18.1', ecosystem: 'npm' } }]);
});
