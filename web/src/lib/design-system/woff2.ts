// Reads the few facts the font tests need out of a WOFF2 file: which glyph a
// character maps to, how wide each glyph is, and what one OpenType feature
// substitutes. Test-only, and small on purpose: no variation support (widths
// are those of the default instance), no composite cmap formats, and only the
// substitution type `tnum` uses.
//
// Formats: https://www.w3.org/TR/WOFF2/ and the OpenType specification's cmap,
// hhea, hmtx and GSUB chapters.
import { brotliDecompressSync } from 'node:zlib';

export interface FontFacts {
	unitsPerEm: number;
	/** Glyph id of a character, 0 when the font has none. */
	glyph(character: string): number;
	/** Advance width of a glyph id, in font units. */
	advance(glyph: number): number;
	/** Glyph id → glyph id of a feature's single substitutions. */
	substitutions(feature: string): Map<number, number>;
}

// WOFF2's known-table list, up to the ones a font here carries by index.
const KNOWN_TAGS =
	'cmap head hhea hmtx maxp name OS/2 post cvt  fpgm glyf loca prep CFF  VORG EBDT EBLC gasp hdmx kern LTSH PCLT VDMX vhea vmtx BASE GDEF GPOS GSUB EBSC JSTF MATH CBDT CBLC COLR CPAL SVG  sbix acnt avar bdat bloc bsln cvar fdsc feat fmtx fvar gvar hsty just lcar mort morx opbd prop trak Zapf Silf Glat Gloc Feat Sill'
		.match(/.{4} ?/g)!
		.map((tag) => tag.slice(0, 4));

function tables(file: Buffer): Map<string, { data: Buffer; transformed: boolean }> {
	if (file.toString('latin1', 0, 4) !== 'wOF2') throw new Error('not a WOFF2 file');
	const count = file.readUInt16BE(12);
	const compressedSize = file.readUInt32BE(20);
	let at = 48;
	const base128 = () => {
		let value = 0;
		for (;;) {
			const byte = file[at++];
			value = value * 128 + (byte & 0x7f);
			if ((byte & 0x80) === 0) return value;
		}
	};
	const directory: Array<{ tag: string; length: number; transformed: boolean }> = [];
	for (let i = 0; i < count; i += 1) {
		const flags = file[at++];
		const known = flags & 0x3f;
		let tag = KNOWN_TAGS[known];
		if (known === 0x3f) {
			tag = file.toString('latin1', at, at + 4);
			at += 4;
		}
		const version = flags >> 6;
		// glyf and loca are transformed at version 0, every other table at 1+.
		const transformed = tag === 'glyf' || tag === 'loca' ? version !== 3 : version !== 0;
		const length = base128();
		directory.push({ tag, transformed, length: transformed ? base128() : length });
	}
	const body = brotliDecompressSync(file.subarray(at, at + compressedSize));
	const out = new Map<string, { data: Buffer; transformed: boolean }>();
	let offset = 0;
	for (const { tag, length, transformed } of directory) {
		out.set(tag, { data: body.subarray(offset, offset + length), transformed });
		offset += length;
	}
	if (offset !== body.length) throw new Error(`WOFF2 directory covers ${offset} of ${body.length} bytes`);
	return out;
}

/** The Basic Multilingual Plane map (cmap format 4). */
function characterMap(cmap: Buffer): (code: number) => number {
	for (let i = 0; i < cmap.readUInt16BE(2); i += 1) {
		const at = cmap.readUInt32BE(4 + i * 8 + 4);
		if (cmap.readUInt16BE(at) !== 4) continue;
		const doubled = cmap.readUInt16BE(at + 6);
		const ends = at + 14;
		const starts = ends + doubled + 2;
		return (code) => {
			for (let segment = 0; segment < doubled; segment += 2) {
				if (code > cmap.readUInt16BE(ends + segment)) continue;
				const start = cmap.readUInt16BE(starts + segment);
				if (code < start) return 0;
				const delta = cmap.readUInt16BE(starts + doubled + segment);
				const rangeAt = starts + 2 * doubled + segment;
				const range = cmap.readUInt16BE(rangeAt);
				if (range === 0) return (code + delta) & 0xffff;
				const glyph = cmap.readUInt16BE(rangeAt + range + 2 * (code - start));
				return glyph === 0 ? 0 : (glyph + delta) & 0xffff;
			}
			return 0;
		};
	}
	throw new Error('no format 4 cmap');
}

function coverage(gsub: Buffer, at: number): number[] {
	const count = gsub.readUInt16BE(at + 2);
	if (gsub.readUInt16BE(at) === 1) return Array.from({ length: count }, (_, i) => gsub.readUInt16BE(at + 4 + i * 2));
	const glyphs: number[] = [];
	for (let i = 0; i < count; i += 1) {
		const range = at + 4 + i * 6;
		for (let glyph = gsub.readUInt16BE(range); glyph <= gsub.readUInt16BE(range + 2); glyph += 1) glyphs.push(glyph);
	}
	return glyphs;
}

function singleSubstitutions(gsub: Buffer, feature: string): Map<number, number> {
	const out = new Map<number, number>();
	const features = gsub.readUInt16BE(6);
	const lookups = gsub.readUInt16BE(8);
	for (let i = 0; i < gsub.readUInt16BE(features); i += 1) {
		const record = features + 2 + i * 6;
		if (gsub.toString('latin1', record, record + 4) !== feature) continue;
		const at = features + gsub.readUInt16BE(record + 4);
		for (let j = 0; j < gsub.readUInt16BE(at + 2); j += 1) {
			const lookup = lookups + gsub.readUInt16BE(lookups + 2 + gsub.readUInt16BE(at + 4 + j * 2) * 2);
			for (let k = 0; k < gsub.readUInt16BE(lookup + 4); k += 1) {
				let type = gsub.readUInt16BE(lookup);
				let subtable = lookup + gsub.readUInt16BE(lookup + 6 + k * 2);
				if (type === 7) {
					type = gsub.readUInt16BE(subtable + 2);
					subtable += gsub.readUInt32BE(subtable + 4);
				}
				if (type !== 1) continue;
				const format = gsub.readUInt16BE(subtable);
				coverage(gsub, subtable + gsub.readUInt16BE(subtable + 2)).forEach((glyph, index) => {
					const to = format === 1 ? (glyph + gsub.readUInt16BE(subtable + 4)) & 0xffff : gsub.readUInt16BE(subtable + 6 + index * 2);
					out.set(glyph, to);
				});
			}
		}
	}
	return out;
}

export function readWoff2(file: Buffer): FontFacts {
	const all = tables(file);
	const table = (tag: string) => {
		const found = all.get(tag);
		if (!found) throw new Error(`no ${tag} table`);
		return found;
	};
	const lookup = characterMap(table('cmap').data);
	const metrics = table('hhea').data.readUInt16BE(34);
	const { data: hmtx, transformed } = table('hmtx');
	const advance = (glyph: number) => {
		const index = Math.min(glyph, metrics - 1);
		// Transformed: a flag byte, then every advance in a row. Otherwise each
		// advance is followed by its left side bearing.
		return transformed ? hmtx.readUInt16BE(1 + index * 2) : hmtx.readUInt16BE(index * 4);
	};
	return {
		unitsPerEm: table('head').data.readUInt16BE(18),
		glyph: (character) => lookup(character.codePointAt(0)!),
		advance,
		substitutions: (feature) => (all.has('GSUB') ? singleSubstitutions(table('GSUB').data, feature) : new Map())
	};
}
