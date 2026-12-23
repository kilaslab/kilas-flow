// Regenerates web/src/lib/workflow-editor/brand-marks.generated.ts from
// unpacked copies of the two icon packages, so the marks can be refreshed or
// extended without editing 30 KB of paths by hand:
//
//   npm pack simple-icons @lobehub/icons-static-svg
//   mkdir si lobe && tar xzf simple-icons-*.tgz -C si && tar xzf lobehub-icons-static-svg-*.tgz -C lobe
//   node web/scripts/gen-brand-marks.mjs si/package lobe/package \
//     web/src/lib/workflow-editor/brand-marks.generated.ts
//
// Neither package is a dependency of the app: only the paths it ships are
// copied, with their licences recorded in THIRD_PARTY_NOTICES.md.
import { readFileSync, writeFileSync } from 'node:fs';

const [SI, LOBE_ROOT, OUT] = process.argv.slice(2);
if (!SI || !LOBE_ROOT || !OUT) {
	console.error('usage: gen-brand-marks.mjs <simple-icons dir> <lobe icons dir> <output .ts>');
	process.exit(2);
}
const LOBE = LOBE_ROOT + '/icons';
const siData = JSON.parse(readFileSync(SI + '/data/simple-icons.json', 'utf8'));
const siArr = Array.isArray(siData) ? siData : siData.icons;
const siVersion = JSON.parse(readFileSync(SI + '/package.json', 'utf8')).version;
const lobeVersion = JSON.parse(readFileSync(LOBE_ROOT + '/package.json', 'utf8')).version;

const mono = ['supabase','googlesheets','gmail','googlecalendar','googledocs','googledrive','telegram','discord','whatsapp','github','airtable','notion','wordpress','youtube','facebook','redis','postgresql','mysql','sqlite','qdrant','wikipedia','modelcontextprotocol','openrouter','reddit','rabbitmq'];
const lobeMono = { openai: { title: 'OpenAI', hex: '000000' } };
const lobeColor = { gemini: 'Google Gemini', claude: 'Claude', mistral: 'Mistral AI', huggingface: 'Hugging Face', cohere: 'Cohere', azure: 'Azure' };

const out = [];
const one = (svg, name) => {
  const paths = [...svg.matchAll(/<path\b([^>]*?)\/?>(?:<\/path>)?/g)];
  if (paths.length !== 1) throw new Error(name + ': expected one path, got ' + paths.length);
  return paths[0][1].match(/\bd="([^"]+)"/)[1];
};
for (const slug of mono) {
  const icon = siArr.find((x) => (x.slug ?? x.title.toLowerCase().replace(/[^a-z0-9]/g, '')) === slug);
  if (!icon) throw new Error('no ' + slug);
  if (icon.license) throw new Error(slug + ' has its own licence');
  const svg = readFileSync(`${SI}/icons/${slug}.svg`, 'utf8');
  out.push(`\t${JSON.stringify(slug)}: { kind: 'mono', title: ${JSON.stringify(icon.title)}, hex: '#${icon.hex}', source: 'simple-icons', path: ${JSON.stringify(one(svg, slug))} }`);
}
for (const [slug, meta] of Object.entries(lobeMono)) {
  const svg = readFileSync(`${LOBE}/${slug}.svg`, 'utf8');
  out.push(`\t${JSON.stringify(slug)}: { kind: 'mono', title: ${JSON.stringify(meta.title)}, hex: '#${meta.hex}', source: 'lobe-icons', fillRule: 'evenodd', path: ${JSON.stringify(one(svg, slug))} }`);
}
for (const [slug, title] of Object.entries(lobeColor)) {
  let svg = readFileSync(`${LOBE}/${slug}-color.svg`, 'utf8').trim();
  if (/<\s*script|foreignObject|\bon[a-z]+\s*=|href\s*=\s*["']\s*(https?:|\/\/|javascript:)/i.test(svg)) throw new Error(slug + ' unsafe');
  svg = svg.replace(/\s(height|width)="1em"/g, '').replace(/\sstyle="[^"]*"/, '').replace(/<title>[^<]*<\/title>/, '').replace('<svg ', '<svg width="24" height="24" ');
  out.push(`\t${JSON.stringify(slug)}: { kind: 'color', title: ${JSON.stringify(title)}, source: 'lobe-icons', svg: ${JSON.stringify(svg)} }`);
}
const file = `// Generated from simple-icons ${siVersion} (CC0-1.0) and @lobehub/icons-static-svg ${lobeVersion} (MIT).
// See THIRD_PARTY_NOTICES.md. Do not edit by hand: regenerate with
// web/scripts/gen-brand-marks.mjs; brand-marks.test.ts checks every entry.
// The marks are the brands' own logos, shown only to say which service a node
// talks to; no artwork from any workflow product is used.

import type { BrandMarkAsset } from './brand-marks.js';

export const BRAND_MARK_ASSETS = {
${out.join(',\n')}
} as const satisfies Record<string, BrandMarkAsset>;
`;
writeFileSync(OUT, file);
console.log('ok', out.length, siVersion, lobeVersion);
