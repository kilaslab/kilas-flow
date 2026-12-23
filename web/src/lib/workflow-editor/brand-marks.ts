import type { Definition } from '#lib/api/generated/models/index.js';
import { BRAND_MARK_ASSETS } from './brand-marks.generated.js';

/**
 * A service's own logo, drawn for the nodes that talk to it.
 *
 * Most marks are one-colour: a single 24×24 path drawn in the brand's colour,
 * inline, so it stays sharp at every size and needs no request. A few logos
 * only read as themselves in their full colours (Gemini's gradient, Claude's
 * orange burst); those are whole SVG documents rendered through `<img>` from a
 * data URL, never inlined, so the browser's image sandbox applies to them as it
 * does to a pack's own artwork.
 *
 * The assets come from Simple Icons (CC0-1.0) and Lobe Icons (MIT); see
 * THIRD_PARTY_NOTICES.md and brand-marks.generated.ts.
 */
export type BrandMarkAsset =
	| { kind: 'mono'; title: string; hex: string; source: 'simple-icons' | 'lobe-icons'; path: string; fillRule?: 'evenodd' }
	| { kind: 'color'; title: string; source: 'lobe-icons'; svg: string };

export type BrandMarkName = keyof typeof BRAND_MARK_ASSETS;

/** What a surface needs to draw a mark: a path and a colour, or an image. */
export type BrandMark =
	| { kind: 'mono'; name: BrandMarkName; title: string; path: string; fillRule?: 'evenodd'; color: string }
	| { kind: 'color'; name: BrandMarkName; title: string; src: string };

/**
 * The mark each built-in node draws, by node type. A tool or trigger variant of
 * an app draws the app's mark, so Gmail, the Gmail Tool and the Gmail Trigger
 * are recognisably the same service on the canvas and in the picker.
 *
 * Nodes for services with no logo under a licence this project can ship
 * (Slack, LinkedIn, Microsoft Outlook, Pinecone, OpenWeatherMap, SerpAPI) keep
 * their glyph, as does every generic node (HTTP Request, Email, RSS, ...).
 */
const MARK_BY_TYPE: Record<string, BrandMarkName> = {
	'kilasflow.supabase': 'supabase',
	'kilasflow.supabaseTool': 'supabase',
	'kilasflow.vectorStoreSupabase': 'supabase',
	'kilasflow.googleSheets': 'googlesheets',
	'kilasflow.googleSheetsTool': 'googlesheets',
	'kilasflow.googleSheetsTrigger': 'googlesheets',
	'kilasflow.gmail': 'gmail',
	'kilasflow.gmailTool': 'gmail',
	'kilasflow.gmailTrigger': 'gmail',
	'kilasflow.googleCalendar': 'googlecalendar',
	'kilasflow.googleCalendarTool': 'googlecalendar',
	'kilasflow.googleCalendarTrigger': 'googlecalendar',
	'kilasflow.googleDocs': 'googledocs',
	'kilasflow.googleDocsTool': 'googledocs',
	'kilasflow.googleDrive': 'googledrive',
	'kilasflow.googleDriveTrigger': 'googledrive',
	'kilasflow.googleGemini': 'gemini',
	'kilasflow.telegramTrigger': 'telegram',
	'kilasflow.discord': 'discord',
	'kilasflow.whatsApp': 'whatsapp',
	'kilasflow.whatsAppTrigger': 'whatsapp',
	'kilasflow.github': 'github',
	'kilasflow.airtable': 'airtable',
	'kilasflow.airtableTool': 'airtable',
	'kilasflow.notion': 'notion',
	'kilasflow.wordpress': 'wordpress',
	'kilasflow.youTube': 'youtube',
	'kilasflow.facebookGraphApi': 'facebook',
	'kilasflow.redis': 'redis',
	'kilasflow.memoryRedisChat': 'redis',
	'kilasflow.postgres': 'postgresql',
	'kilasflow.postgresTool': 'postgresql',
	'kilasflow.memoryPostgresChat': 'postgresql',
	'kilasflow.vectorStorePGVector': 'postgresql',
	'kilasflow.mysql': 'mysql',
	'kilasflow.sqlite': 'sqlite',
	'kilasflow.vectorStoreQdrant': 'qdrant',
	'kilasflow.wikipediaTool': 'wikipedia',
	'kilasflow.mcpClientTool': 'modelcontextprotocol',
	'kilasflow.mcpTrigger': 'modelcontextprotocol',
	'kilasflow.lmChatOpenRouter': 'openrouter',
	'kilasflow.reddit': 'reddit',
	'kilasflow.rabbitmqTrigger': 'rabbitmq',
	'kilasflow.openAi': 'openai',
	'kilasflow.lmChatOpenAi': 'openai',
	'kilasflow.lmChatAnthropic': 'claude',
	'kilasflow.embeddingsMistralCloud': 'mistral',
	'kilasflow.embeddingsHuggingFaceInference': 'huggingface',
	'kilasflow.lmOpenHuggingFaceInference': 'huggingface',
	'kilasflow.embeddingsCohere': 'cohere',
	'kilasflow.lmChatAzureOpenAi': 'azure',
	'kilasflow.embeddingsAzureOpenAi': 'azure'
};

/** The node types that draw a brand mark, for tests and documentation. */
export const BRANDED_NODE_TYPES: readonly string[] = Object.keys(MARK_BY_TYPE);

/**
 * Below this relative luminance a brand colour (GitHub's near-black, SQLite's
 * navy, the black of Wikipedia and OpenAI) would vanish on the dark theme's
 * tiles, so the mark is drawn in the theme's foreground instead. Every other
 * mark keeps its own colour on both themes: a logo that changes colour stops
 * being the logo.
 */
export const DARK_BRAND_LUMINANCE = 0.08;

/** WCAG relative luminance of a `#rrggbb` colour. */
export function relativeLuminance(hex: string): number {
	const value = hex.replace('#', '');
	const channel = (offset: number) => {
		const c = parseInt(value.slice(offset, offset + 2), 16) / 255;
		return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
	};
	return 0.2126 * channel(0) + 0.7152 * channel(2) + 0.0722 * channel(4);
}

/** The colour a one-colour mark is drawn in. */
export function markColor(hex: string): string {
	return relativeLuminance(hex) < DARK_BRAND_LUMINANCE ? 'var(--kf-fg)' : hex;
}

/** A full-colour mark as an image source the browser renders sandboxed. */
export function markImageSource(svg: string): string {
	return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
}

const cache = new Map<BrandMarkName, BrandMark>();

function resolve(name: BrandMarkName): BrandMark {
	const cached = cache.get(name);
	if (cached) return cached;
	const asset: BrandMarkAsset = BRAND_MARK_ASSETS[name];
	const mark: BrandMark =
		asset.kind === 'mono'
			? { kind: 'mono', name, title: asset.title, path: asset.path, fillRule: asset.fillRule, color: markColor(asset.hex) }
			: { kind: 'color', name, title: asset.title, src: markImageSource(asset.svg) };
	cache.set(name, mark);
	return mark;
}

/** The brand mark a node draws, or null when it draws its glyph. */
export function brandMark(definition: Pick<Definition, 'type'>): BrandMark | null {
	const name = MARK_BY_TYPE[definition.type];
	return name ? resolve(name) : null;
}
