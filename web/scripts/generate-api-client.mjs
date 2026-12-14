import { readFile, rm, writeFile } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { dumpOpenAPISpec, run } from '../../scripts/openapi-spec.mjs';

const webDir = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const generatedSpecPath = join(webDir, '.tmp', 'openapi.json');

try {
	await dumpOpenAPISpec(generatedSpecPath);
	const spec = JSON.parse(await readFile(generatedSpecPath, 'utf8'));
	await writeFile(generatedSpecPath, JSON.stringify(normalizeQueryArrays(spec)));
	await run('pnpm', ['exec', 'orval', '--config', 'orval.config.ts'], webDir);
} finally {
	await rm(dirname(generatedSpecPath), { recursive: true, force: true });
}

/**
 * huma describes a slice query parameter as `type: ["array", "null"]`, the
 * OpenAPI 3.1 spelling of a nullable array. orval only recognises a query
 * parameter as an array when its type is exactly "array", so for such a
 * parameter it stringifies the whole array (`metadata=a=1,b=2`) instead of
 * repeating it (`metadata=a=1&metadata=b=2`) as `explode: true` asks. A query
 * string has no null, only an absent parameter, so the "null" member carries
 * nothing here and dropping it is what lets orval serialise the parameter as
 * the spec describes. Only the copy handed to orval changes; the published
 * spec is untouched.
 */
function normalizeQueryArrays(spec) {
	for (const pathItem of Object.values(spec.paths ?? {})) {
		for (const operation of Object.values(pathItem ?? {})) {
			for (const parameter of operation?.parameters ?? []) {
				const type = parameter?.schema?.type;
				if (parameter.in !== 'query' || !Array.isArray(type)) continue;
				const rest = type.filter((member) => member !== 'null');
				if (rest.length === 1 && rest[0] === 'array') parameter.schema.type = 'array';
			}
		}
	}
	return spec;
}
