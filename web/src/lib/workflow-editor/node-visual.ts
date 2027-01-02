import type { Component } from 'svelte';

import Archive from '@lucide/svelte/icons/archive';
import ArrowBigUp from '@lucide/svelte/icons/arrow-big-up';
import ArrowDownUp from '@lucide/svelte/icons/arrow-down-up';
import ArrowDownWideNarrow from '@lucide/svelte/icons/arrow-down-wide-narrow';
import ArrowRight from '@lucide/svelte/icons/arrow-right';
import Asterisk from '@lucide/svelte/icons/asterisk';
import Axis3d from '@lucide/svelte/icons/axis-3d';
import Bot from '@lucide/svelte/icons/bot';
import BookOpen from '@lucide/svelte/icons/book-open';
import Box from '@lucide/svelte/icons/box';
import Boxes from '@lucide/svelte/icons/boxes';
import Braces from '@lucide/svelte/icons/braces';
import BriefcaseBusiness from '@lucide/svelte/icons/briefcase-business';
import Brain from '@lucide/svelte/icons/brain';
import Calculator from '@lucide/svelte/icons/calculator';
import CalendarClock from '@lucide/svelte/icons/calendar-clock';
import CalendarDays from '@lucide/svelte/icons/calendar-days';
import ChartColumn from '@lucide/svelte/icons/chart-column';
import ChartNetwork from '@lucide/svelte/icons/chart-network';
import ChartScatter from '@lucide/svelte/icons/chart-scatter';
import CircleHelp from '@lucide/svelte/icons/circle-help';
import ClipboardList from '@lucide/svelte/icons/clipboard-list';
import Clock from '@lucide/svelte/icons/clock';
import Cloud from '@lucide/svelte/icons/cloud';
import CloudCog from '@lucide/svelte/icons/cloud-cog';
import CloudSun from '@lucide/svelte/icons/cloud-sun';
import Code from '@lucide/svelte/icons/code';
import CodeXml from '@lucide/svelte/icons/code-xml';
import Coins from '@lucide/svelte/icons/coins';
import CopyMinus from '@lucide/svelte/icons/copy-minus';
import CornerDownLeft from '@lucide/svelte/icons/corner-down-left';
import Cylinder from '@lucide/svelte/icons/cylinder';
import Database from '@lucide/svelte/icons/database';
import DatabaseBackup from '@lucide/svelte/icons/database-backup';
import DatabaseSearch from '@lucide/svelte/icons/database-search';
import DatabaseZap from '@lucide/svelte/icons/database-zap';
import FaceGrinning from '@lucide/svelte/icons/face-grinning';
import FileArchive from '@lucide/svelte/icons/file-archive';
import FileCode from '@lucide/svelte/icons/file-code';
import FileDown from '@lucide/svelte/icons/file-down';
import FileOutput from '@lucide/svelte/icons/file-output';
import FilePenLine from '@lucide/svelte/icons/file-pen-line';
import FileSpreadsheet from '@lucide/svelte/icons/file-spreadsheet';
import FileText from '@lucide/svelte/icons/file-text';
import Filter from '@lucide/svelte/icons/filter';
import Folder from '@lucide/svelte/icons/folder';
import CodeBot from '#lib/components/workflow-editor/glyphs/code-bot.svelte';
import FolderCog from '@lucide/svelte/icons/folder-cog';
import FolderOpen from '@lucide/svelte/icons/folder-open';
import GitCompare from '@lucide/svelte/icons/git-compare';
import GitPullRequest from '@lucide/svelte/icons/git-pull-request';
import Globe from '@lucide/svelte/icons/globe';
import Group from '@lucide/svelte/icons/group';
import HardDrive from '@lucide/svelte/icons/hard-drive';
import Hash from '@lucide/svelte/icons/hash';
import Headset from '@lucide/svelte/icons/headset';
import Hexagon from '@lucide/svelte/icons/hexagon';
import Hammer from '@lucide/svelte/icons/hammer';
import History from '@lucide/svelte/icons/history';
import IdCard from '@lucide/svelte/icons/id-card';
import ImageIcon from '@lucide/svelte/icons/image';
import Inbox from '@lucide/svelte/icons/inbox';
import KeyRound from '@lucide/svelte/icons/key-round';
import Layers from '@lucide/svelte/icons/layers';
import LayoutTemplate from '@lucide/svelte/icons/layout-template';
import GraduationCap from '@lucide/svelte/icons/graduation-cap';
import Lightbulb from '@lucide/svelte/icons/lightbulb';
import Link from '@lucide/svelte/icons/link';
import ListChecks from '@lucide/svelte/icons/list-checks';
import ListEnd from '@lucide/svelte/icons/list-end';
import Mail from '@lucide/svelte/icons/mail';
import MemoryStick from '@lucide/svelte/icons/memory-stick';
import GitFork from '@lucide/svelte/icons/git-fork';
import Merge from '@lucide/svelte/icons/merge';
import MessageCircle from '@lucide/svelte/icons/message-circle';
import MessageCircleMore from '@lucide/svelte/icons/message-circle-more';
import MessageSquareQuote from '@lucide/svelte/icons/message-square-quote';
import MessagesSquare from '@lucide/svelte/icons/messages-square';
import Mountain from '@lucide/svelte/icons/mountain';
import MousePointerClick from '@lucide/svelte/icons/mouse-pointer-click';
import Network from '@lucide/svelte/icons/network';
import Newspaper from '@lucide/svelte/icons/newspaper';
import NotebookTabs from '@lucide/svelte/icons/notebook-tabs';
import NotebookText from '@lucide/svelte/icons/notebook-text';
import OctagonAlert from '@lucide/svelte/icons/octagon-alert';
import Orbit from '@lucide/svelte/icons/orbit';
import PackageCheck from '@lucide/svelte/icons/package-check';
import Pause from '@lucide/svelte/icons/pause';
import PencilLine from '@lucide/svelte/icons/pencil-line';
import Rabbit from '@lucide/svelte/icons/rabbit';
import Radio from '@lucide/svelte/icons/radio';
import Repeat from '@lucide/svelte/icons/repeat';
import Route from '@lucide/svelte/icons/route';
import Scissors from '@lucide/svelte/icons/scissors';
import Search from '@lucide/svelte/icons/search';
import Send from '@lucide/svelte/icons/send';
import Server from '@lucide/svelte/icons/server';
import Sheet from '@lucide/svelte/icons/sheet';
import UserCheck from '@lucide/svelte/icons/user-check';
import UsersRound from '@lucide/svelte/icons/users-round';
import ShieldCheck from '@lucide/svelte/icons/shield-check';
import Sigma from '@lucide/svelte/icons/sigma';
import Signpost from '@lucide/svelte/icons/signpost';
import Sparkles from '@lucide/svelte/icons/sparkles';
import SquarePlay from '@lucide/svelte/icons/square-play';
import Split from '@lucide/svelte/icons/split';
import SquareTerminal from '@lucide/svelte/icons/square-terminal';
import Stamp from '@lucide/svelte/icons/stamp';
import StickyNote from '@lucide/svelte/icons/sticky-note';
import Table from '@lucide/svelte/icons/table';
import TableProperties from '@lucide/svelte/icons/table-properties';
import Tags from '@lucide/svelte/icons/tags';
import Terminal from '@lucide/svelte/icons/terminal';
import TreePine from '@lucide/svelte/icons/tree-pine';
import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
import Type from '@lucide/svelte/icons/type';
import Ungroup from '@lucide/svelte/icons/ungroup';
import Waypoints from '@lucide/svelte/icons/waypoints';
import Webhook from '@lucide/svelte/icons/webhook';
import Wind from '@lucide/svelte/icons/wind';
import Workflow from '@lucide/svelte/icons/workflow';
import Worm from '@lucide/svelte/icons/worm';
import Wrench from '@lucide/svelte/icons/wrench';
import Zap from '@lucide/svelte/icons/zap';

import type { Definition, Node as WorkflowNode, Port } from '#lib/api/generated/models/index.js';
import { brandMark, type BrandMark } from './brand-marks.js';
import { hasNodeCopy } from '#lib/i18n/node-copy.js';
import { isExpression } from './parameter';
import { propertyVisible, withDefaults } from './visibility';

/**
 * A node's silhouette on the canvas, and the one thing a reader learns before
 * reading any text.
 *
 * - `trigger` — a rounded left edge. The flow enters here.
 * - `step` — a square. It runs in sequence.
 * - `hub` — a wide pill. It runs in sequence and takes attachments underneath.
 * - `attachment` — a circle. It configures another node rather than running in
 *   line with the items.
 *
 * Every shape is derived from the ports the registry declares, never from a
 * list of known type names, so a node type added on the server arrives with the
 * right silhouette and no frontend change.
 */
export type NodeShape = 'trigger' | 'step' | 'hub' | 'attachment';

export type NodeVisual = {
	icon: Component;
	/** Set when the node ships its own artwork, which is rendered instead. */
	iconURL: string | null;
	/**
	 * Whether that artwork is one of ours, a one-colour line drawing that takes
	 * the node's colour. An image has no colour to inherit: it was drawn black,
	 * which on the dark canvas is no picture at all.
	 */
	ownArtwork: boolean;
	/** The service's own logo, drawn instead of the glyph when the node has no artwork of its own. */
	brand: BrandMark | null;
	/** A colour or CSS custom property reference, applied as `--node-accent`. */
	accent: string;
	/** Which of the six glyph families the node is drawn in. */
	category: NodeCategory;
	shape: NodeShape;
};

/**
 * The glyph families of the canvas, one `--kf-cat-*` token each.
 *
 * The building blocks every workflow is made of (triggers, AI, flow control,
 * data shaping, utilities) are drawn in their family's colour so a canvas reads
 * by role at a glance, with six colours at most. An integration (an app, a
 * database, a file service, anything a pack adds) keeps its brand hue, so Slack
 * still reads as Slack, but through the harmoniser in `glyphAccent`.
 */
export type NodeCategory = 'trigger' | 'ai' | 'flow' | 'data' | 'app' | 'utility';

/** Server categories whose nodes are building blocks, by the family they draw in. */
const BUILDING_BLOCKS: Record<string, Exclude<NodeCategory, 'app'>> = {
	triggers: 'trigger',
	ai: 'ai',
	flow: 'flow',
	transform: 'data',
	datastore: 'data',
	core: 'utility',
	annotation: 'utility',
	imported: 'utility',
	test: 'utility'
};

/**
 * The few core nodes whose server category ("Core") says where they live in
 * the picker but not what they do. IF and Merge route items like Switch and
 * Filter; Set and Extract From File shape them like Aggregate and Sort.
 */
const FAMILY_BY_TYPE: Record<string, Exclude<NodeCategory, 'app'>> = {
	'kilasflow.if': 'flow',
	'kilasflow.merge': 'flow',
	'kilasflow.stopAndError': 'flow',
	'kilasflow.set': 'data',
	'kilasflow.extractFromFile': 'data'
};

/** Categories a stand-in is filed under: never a trigger, whatever its wiring. */
const STAND_INS = new Set(['imported', 'unavailable']);

/**
 * The family a node is drawn in. A node with no inputs that starts a workflow
 * is a trigger wherever the server filed it; otherwise its type or category
 * decides, and any category this list does not name is an integration.
 */
export function nodeCategory(definition: Definition, ports?: ResolvedPorts): NodeCategory {
	const category = (definition.category ?? '').trim().toLowerCase();
	if (STAND_INS.has(category)) return 'utility';
	if (nodeShape(definition, ports) === 'trigger' && !isAnnotation(definition)) return 'trigger';
	return FAMILY_BY_TYPE[definition.type] ?? BUILDING_BLOCKS[category] ?? 'app';
}

/** A colour the server sent, accepted only as a plain hex so it can be harmonised. */
const HEX_COLOUR = /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i;

/**
 * The colour a node's glyph is drawn in.
 *
 * A building block takes its family token. An integration with a brand colour
 * keeps that colour's hue at the theme's glyph lightness and a capped chroma
 * (`--kf-glyph-l`), so a black or neon brand colour still reads on both
 * themes; one without a usable colour falls back to the app token.
 */
export function glyphAccent(definition: Definition, category: NodeCategory): string {
	if (category !== 'app') return `var(--kf-cat-${category})`;
	const brand = (definition.iconColor ?? '').trim();
	if (!HEX_COLOUR.test(brand) || readsAsDanger(brand)) return 'var(--kf-cat-app)';
	return `oklch(from ${brand} var(--kf-glyph-l) min(c, 0.12) h)`;
}

/** --kf-danger's hue in both themes (app.css). */
export const DANGER_HUE = 25;

/**
 * Whether a brand colour, once harmonised, would read as the error state: a
 * saturated hue within 20° of --kf-danger (FEAT-xj5tv6 AC5). Such a glyph
 * takes the app token instead, so a red brand never looks like a failure.
 * Greys keep their hue: they carry too little chroma to read as red.
 */
export function readsAsDanger(hex: string): boolean {
	const { c, h } = hexToOklch(hex);
	if (c < 0.04) return false;
	const distance = Math.abs(((h - DANGER_HUE + 540) % 360) - 180);
	return distance <= 20;
}

/** sRGB hex to OKLCH (Björn Ottosson's matrices), for the hue check above. */
export function hexToOklch(hex: string): { l: number; c: number; h: number } {
	let digits = hex.replace('#', '');
	if (digits.length === 3) digits = [...digits].map((d) => d + d).join('');
	const channel = (offset: number) => {
		const v = parseInt(digits.slice(offset, offset + 2), 16) / 255;
		return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
	};
	const [r, g, b] = [channel(0), channel(2), channel(4)];
	const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
	const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
	const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
	const L = 0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s;
	const A = 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s;
	const B = 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s;
	const h = (Math.atan2(B, A) * 180) / Math.PI;
	return { l: L, c: Math.hypot(A, B), h: h < 0 ? h + 360 : h };
}

/**
 * Glyphs this editor ships, keyed by the name a definition asks for.
 *
 * This is not the old type-to-icon map wearing a new hat. That map keyed on the
 * *node type*, so a node the editor had never heard of got a grey box; this
 * keys on a name the **server** chose, so a node added on the server picks a
 * glyph without a frontend change. A node whose artwork is not a builtin glyph
 * ships its own bytes and is served by the icon route instead.
 */
const GLYPHS: Record<string, Component> = {
	archive: Archive,
	'arrow-down-up': ArrowDownUp,
	'arrow-big-up': ArrowBigUp,
	'arrow-down-wide-narrow': ArrowDownWideNarrow,
	'arrow-right': ArrowRight,
	asterisk: Asterisk,
	'axis-3d': Axis3d,
	bot: Bot,
	'book-open': BookOpen,
	search: Search,
	box: Box,
	boxes: Boxes,
	braces: Braces,
	'briefcase-business': BriefcaseBusiness,
	brain: Brain,
	// An older name the server may still send for the alert glyph; both map to
	// the same lucide icon so a cached catalogue and a fresh one agree.
	'alert-triangle': TriangleAlert,
	'face-grinning': FaceGrinning,
	'file-archive': FileArchive,
	'file-code': FileCode,
	'file-down': FileDown,
	'file-pen-line': FilePenLine,
	'file-spreadsheet': FileSpreadsheet,
	'file-text': FileText,
	'layout-template': LayoutTemplate,
	'package-check': PackageCheck,
	'shield-check': ShieldCheck,
	'user-check': UserCheck,
	'users-round': UsersRound,
	'triangle-alert': TriangleAlert,
	'octagon-alert': OctagonAlert,
	'calendar-clock': CalendarClock,
	'calendar-days': CalendarDays,
	'chart-column': ChartColumn,
	'chart-network': ChartNetwork,
	'chart-scatter': ChartScatter,
	calculator: Calculator,
	clock: Clock,
	cloud: Cloud,
	'cloud-cog': CloudCog,
	'cloud-sun': CloudSun,
	code: Code,
	coins: Coins,
	'code-xml': CodeXml,
	'copy-minus': CopyMinus,
	'circle-help': CircleHelp,
	'clipboard-list': ClipboardList,
	cylinder: Cylinder,
	database: Database,
	'database-backup': DatabaseBackup,
	'database-search': DatabaseSearch,
	'database-zap': DatabaseZap,
	'file-output': FileOutput,
	filter: Filter,
	folder: Folder,
	'code-bot': CodeBot,
	'folder-cog': FolderCog,
	'folder-open': FolderOpen,
	form: ClipboardList,
	'git-branch': Split,
	'git-compare': GitCompare,
	'git-fork': GitFork,
	'git-merge': Merge,
	'git-pull-request': GitPullRequest,
	globe: Globe,
	'graduation-cap': GraduationCap,
	group: Group,
	'hard-drive': HardDrive,
	hash: Hash,
	headset: Headset,
	hexagon: Hexagon,
	hammer: Hammer,
	history: History,
	image: ImageIcon,
	inbox: Inbox,
	'key-round': KeyRound,
	layers: Layers,
	lightbulb: Lightbulb,
	link: Link,
	'list-end': ListEnd,
	'list-checks': ListChecks,
	mail: Mail,
	'message-circle': MessageCircle,
	'message-circle-more': MessageCircleMore,
	'message-square-quote': MessageSquareQuote,
	'messages-square': MessagesSquare,
	'memory-stick': MemoryStick,
	mountain: Mountain,
	'mouse-pointer-click': MousePointerClick,
	network: Network,
	newspaper: Newspaper,
	'notebook-tabs': NotebookTabs,
	'notebook-text': NotebookText,
	orbit: Orbit,
	pause: Pause,
	pencil: PencilLine,
	rabbit: Rabbit,
	radio: Radio,
	reply: CornerDownLeft,
	repeat: Repeat,
	route: Route,
	scissors: Scissors,
	send: Send,
	server: Server,
	sheet: Sheet,
	sigma: Sigma,
	signpost: Signpost,
	sparkles: Sparkles,
	'square-play': SquarePlay,
	'square-terminal': SquareTerminal,
	stamp: Stamp,
	'id-card': IdCard,
	'sticky-note': StickyNote,
	table: Table,
	'table-properties': TableProperties,
	tags: Tags,
	terminal: Terminal,
	'tree-pine': TreePine,
	type: Type,
	ungroup: Ungroup,
	waypoints: Waypoints,
	webhook: Webhook,
	wind: Wind,
	workflow: Workflow,
	worm: Worm,
	wrench: Wrench,
	zap: Zap
};

/**
 * The names the editor can draw, and the JSON list that keeps the two sides
 * honest: the server test (nodes/glyphs_test.go) refuses a definition naming a
 * builtin glyph absent from glyphs.json, and the frontend test refuses a
 * glyphs.json entry absent from this map. Adding an icon means touching the
 * JSON and both tests, never the canvas.
 */
export const BUILTIN_GLYPHS = GLYPHS;

/** The prefix that marks a glyph the editor already imports. */
const BUILTIN_PREFIX = 'builtin:';

/**
 * The fallback glyph, used when a node names one this build does not ship.
 *
 * Deliberately distinguishable from a real icon: it means "this editor is older
 * than this node", which is a different thing from "this node looks like a
 * box", and a user seeing it should be able to tell.
 */
export const FALLBACK_GLYPH = Box;

/** Tile geometry per silhouette, shared by the editor and the replay canvas.
 *
 * Compact default (n8n-like density): a step/trigger tile is 4.25rem (68px)
 * square so long chains fit, with hub/attachment scaled proportionally. The
 * name band below stays wider than the tile; layout.ts accounts for it. */
export const TILE: Record<NodeShape, string> = {
	trigger: 'h-17 w-17 rounded-l-[2.125rem] rounded-r-lg',
	step: 'h-17 w-17 rounded-lg',
	hub: 'h-14 min-w-36 max-w-60 gap-2 rounded-xl px-3',
	attachment: 'size-12 rounded-full'
};

/** Glyph size per silhouette. A hub and an attachment carry a smaller icon. */

/**
 * Selection and validation cues for a canvas tile. Shared by the editor and
 * the replay node so both surfaces paint the same chrome from the same rules.
 *
 * Run state is not here: it is drawn by the `data-run-state` rules in app.css
 * (FEAT-4bvcrb), which override the border through `--run-border` and
 * widen the selection halo past their ring through `--run-ring-reach`.
 */
export type NodeChromeState = {
	selected?: boolean;
	invalid?: boolean;
};

/** Border colour for the tile given selection and validation; a run state overrides it. */
export function nodeChromeBorder(state: NodeChromeState): string {
	return `var(--run-border, ${restingBorder(state)})`;
}

function restingBorder(state: NodeChromeState): string {
	if (state.invalid) return 'var(--kf-run-error)';
	// One selection colour on every tile, whatever its category or brand colour
	// (BUG-ywbvfa); it follows an embed host's accent through --kf-accent-src.
	if (state.selected) return 'var(--kf-selection)';
	// One neutral outline for every tile: the glyph carries the node's colour,
	// the chrome never does (FEAT-xj5tv6).
	return 'var(--kf-border-strong)';
}

/** Elevation and focus ring for the tile. */
export function nodeChromeShadow(state: NodeChromeState): string {
	if (state.invalid) return 'var(--kf-node-shadow-invalid)';
	// The halo starts where a run ring ends, so selecting a running or failed
	// node shows both.
	if (state.selected) return '0 0 0 calc(2px + var(--run-ring-reach, 0px)) var(--kf-selection-halo), var(--kf-shadow-1)';
	// Soft card lift so nodes read as tiles rather than flat glyphs when zoomed
	// out; each theme tunes its own (a dark-tuned shadow muddies light).
	return 'var(--kf-node-shadow)';
}

/**
 * Icon geometry inside a card-like tile.
 *
 * A step or trigger tile draws its picture straight on the tile, large, the way
 * a reader recognises an app's logo; a tinted badge inside a 68px tile left the
 * glyph at a third of the tile and muddied brand colours. A hub keeps a badge
 * because its name sits beside the icon, and the badge separates the two. An
 * attachment's circle is small enough that the circle is the badge.
 */
export function nodeIconBadgeClass(shape: NodeShape): string {
	if (shape === 'hub') return 'grid size-8 shrink-0 place-items-center rounded-lg border';
	return 'grid place-items-center';
}

/** Whether the icon sits in a tinted badge of its own (only a hub's does). */
export function nodeIconHasBadge(shape: NodeShape): boolean {
	return shape === 'hub';
}

/** What NodeGlyph draws for a node. */
export type NodeGlyphKind = 'brand-mono' | 'brand-color' | 'artwork' | 'artwork-mono' | 'glyph';

/**
 * Which picture a node draws, in order: the service's own logo, then artwork
 * the node type serves from the icon route, then its lucide glyph.
 *
 * The logo comes first because the brand table only names first-party
 * `kilasflow.*` types, and several of those (OpenAI, Gemini, Facebook Graph)
 * serve a hand-drawn stand-in for the logo they could not ship before. A
 * pack's own type is never in the table, so its artwork is untouched.
 */
export function nodeGlyphKind(visual: Pick<NodeVisual, 'brand' | 'iconURL' | 'ownArtwork'>): NodeGlyphKind {
	if (visual.brand?.kind === 'mono') return 'brand-mono';
	if (visual.brand?.kind === 'color') return 'brand-color';
	if (visual.iconURL) return visual.ownArtwork ? 'artwork-mono' : 'artwork';
	return 'glyph';
}

export function glyphClass(shape: NodeShape): string {
	if (shape === 'trigger' || shape === 'step') return 'size-8';
	if (shape === 'attachment') return 'size-6';
	return 'size-5';
}

/** The side of the `+` an unconnected output carries, which is also the least a target may be (WCAG 2.5.8). */
const PORT_PITCH = 24;
/** One row of a tile with many outputs: the port, its name and its `+`, clear of the rows beside it. */
const PORT_ROW = 28;
/** What is left of a tall tile above its first port and below its last one. */
const PORT_INSET = 14;
/** The most ports a side of an ordinary tile holds. With more, the tile grows. */
const PORTS_ON_A_TILE = 3;
/** The height each silhouette is cut to in TILE. */
const TILE_HEIGHT: Record<NodeShape, number> = { trigger: 68, step: 68, hub: 56, attachment: 48 };

/** Whether a side carries more ports than an ordinary tile has room for: then each port gets a row of its own. */
export function portsInRows(count: number): boolean {
	return count > PORTS_ON_A_TILE;
}

/**
 * Where a port sits along one edge of a tile: a `+` apart around the middle,
 * or a row apart on a tile that has rows. Spread evenly over a 68px tile, two of
 * them are 23px apart and eight of them 8px, and names and `+` buttons lay over
 * each other.
 */
export function portOffset(index: number, count: number): string {
	if (count === 1) return '50%';
	return `calc(50% + ${(index - (count - 1) / 2) * (portsInRows(count) ? PORT_ROW : PORT_PITCH)}px)`;
}

/**
 * How tall a tile is with this many main ports on its sides, and how far it
 * reaches above the place its node is saved at; null where the ordinary tile
 * does.
 *
 * It grows by as much above as below, so its middle stays where it was. The wire
 * into it stays straight, and in a workflow made before the steps
 * above and below it give up half the room each instead of the lower one all of
 * it.
 */
export function tallTile(shape: NodeShape, inputs: number, outputs: number): { height: number; above: number } | null {
	const count = Math.max(inputs, outputs);
	if (!portsInRows(count)) return null;
	const height = (count - 1) * PORT_ROW + 2 * PORT_INSET;
	return { height, above: (height - TILE_HEIGHT[shape]) / 2 };
}

/**
 * The width one attachment slot gets under a hub: its label, on up to two
 * lines ("Output / Parser"), clear of the ones beside it.
 */
export const ATTACHMENT_SLOT = 48;
/** The narrowest hub there is (`min-w-36`). */
const HUB_MIN_WIDTH = 144;
/** Past this many slots a hub would be wider than what it is attached to. */
const LABELLED_SLOTS_MAX = 8;

/** Whether the slots under a hub print their names, or are too many to. */
export function labelsAttachments(count: number): boolean {
	return count <= LABELLED_SLOTS_MAX;
}

/**
 * How wide a hub is at least, so every slot's label has a slot's width to
 * itself. The labels used to be cut ("Chat Mo…", "Output …") and stacked in
 * rows to fit a tile that did not know how many it carried.
 */
export function hubMinWidth(count: number): number {
	return labelsAttachments(count) ? Math.max(HUB_MIN_WIDTH, count * ATTACHMENT_SLOT) : HUB_MIN_WIDTH;
}

/** The middle of slot `index` of `count` equal slots along a hub's lower edge, as a percentage. */
export function slotOffset(index: number, count: number): string {
	return `${((index + 0.5) / count) * 100}%`;
}

/**
 * How wide the name of one of `count` slots may be: its share of the tile, and
 * never under a slot's width. A name held to the narrowest slot was cut
 * ("embeddin") under a tile with room for it.
 */
export function slotWidth(count: number): string {
	return `max(${ATTACHMENT_SLOT}px, ${100 / count}%)`;
}

/**
 * A readable name for the node type an import placeholder stands in for.
 *
 * `@n8n/n8n-nodes-langchain.toolSerpApi` becomes "Tool Serp Api": the package
 * path is dropped and the remainder is split on camel-case. The words keep
 * their original order because the leading word is often the meaningful kind
 * (tool, model, chain) and reordering would invent a taxonomy the type string
 * does not actually carry.
 */
export function friendlyOriginalType(originalType: string | null | undefined): string | null {
	if (!originalType) return null;
	const leaf = originalType.includes('.') ? (originalType.split('.').pop() ?? originalType) : originalType;
	const words = leaf
		.replace(/([a-z0-9])([A-Z])/g, '$1 $2')
		.replace(/([A-Z]+)([A-Z][a-z])/g, '$1 $2')
		.trim()
		.split(/\s+/)
		.filter(Boolean);
	if (words.length === 0) return null;
	const [first, ...rest] = words;
	return [first.charAt(0).toUpperCase() + first.slice(1), ...rest].join(' ');
}

/**
 * How one node is drawn, entirely from what the server declared.
 *
 * Nothing here keys on a node type. A type the editor has never seen arrives
 * with its own glyph or artwork, its own accent and its own subtitle, and needs
 * no frontend change — which is the whole point, because a generated pack of a
 * hundred operations is not going to get hand-written entries.
 *
 * `ports` are the node's ports as its configuration resolves them
 * (resolvedPorts). The silhouette follows those, not the type's static list: a
 * vector store is a step as the picker shows it and a hub once its mode gives it
 * embedding, document or vectorStore attachments.
 */
export function nodeVisual(definition: Definition, ports?: ResolvedPorts): NodeVisual {
	const category = nodeCategory(definition, ports);
	return {
		icon: builtinGlyph(definition),
		iconURL: servedIconURL(definition),
		ownArtwork: definition.type.startsWith('kilasflow.'),
		brand: brandMark(definition),
		accent: glyphAccent(definition, category),
		category,
		shape: nodeShape(definition, ports)
	};
}

/** The lucide component a definition names, or the fallback. */
function builtinGlyph(definition: Definition): Component {
	const name = definition.icon?.light ?? '';
	if (!name.startsWith(BUILTIN_PREFIX)) return FALLBACK_GLYPH;
	return GLYPHS[name.slice(BUILTIN_PREFIX.length)] ?? FALLBACK_GLYPH;
}

/**
 * The icon route for a node that ships its own artwork, or null.
 *
 * Rendered through `<img src>` rather than inlined: SVG is an active document
 * format, the editor is embedded in customer pages, and an `<img>` gives the
 * browser's own image sandbox for free.
 */
export function servedIconURL(definition: Definition, theme = 'light'): string | null {
	const name = definition.icon?.light ?? '';
	if (!name || name.startsWith(BUILTIN_PREFIX)) return null;
	const version = encodeURIComponent(String(definition.version));
	return `/api/v1/node-types/${encodeURIComponent(definition.type)}/icon?version=${version}&theme=${encodeURIComponent(theme)}`;
}

/** A node's ports once its own configuration has been applied. */
export type ResolvedPorts = { inputs: Port[]; outputs: Port[] };

export function nodeShape(definition: Definition, ports?: ResolvedPorts): NodeShape {
	const inputs = ports?.inputs ?? definition.inputs ?? [];
	const outputs = ports?.outputs ?? definition.outputs ?? [];

	// Order matters. A tool has no inputs at all and would otherwise read as a
	// trigger, so what a node *provides* is settled before what it consumes —
	// except when it does both, which needs the width a hub has and an
	// attachment does not.
	if (inputs.some(isAttachment)) return 'hub';
	if (outputs.some(isAttachment)) return 'attachment';
	if (inputs.length === 0) return 'trigger';
	return 'step';
}

export function isAttachment(port: Port): boolean {
	return port.kind !== 'main';
}

/**
 * Whether a node annotates the canvas instead of executing.
 *
 * Decided by the behavioural group, not by the type name: the registry marks
 * the organization group "annotates the canvas and never executes", and a
 * sticky note is the member of it. A second annotation node added server-side
 * is drawn as an annotation here without a frontend change.
 */
export function isAnnotation(definition: Definition): boolean {
	return (definition.group ?? []).includes('organization');
}

export function mainPorts(ports: Port[] | null | undefined): Port[] {
	return (ports ?? []).filter((port) => !isAttachment(port));
}

export function attachmentPorts(ports: Port[] | null | undefined): Port[] {
	return (ports ?? []).filter(isAttachment);
}

/**
 * The definition an import placeholder is drawn with: only the ports its edges
 * use.
 *
 * A placeholder's definition is the widest member of the arity family the
 * import registered — main in and out plus twelve AI ports each way — three
 * times wider than the node it stands in for, with every label printed over
 * its neighbours. A placeholder never runs, so an unwired port has nothing to
 * offer. Inputs and outputs are matched separately because both sides have a
 * port called `main`: a tool wired only by its AI output keeps no main input,
 * and so draws as the sub-node circle it stands in for. Only when nothing is
 * wired at all does the tile keep a plain main in and out, so it can still be
 * wired by hand.
 */
export function placeholderDefinition(
	definition: Definition,
	wiredInputs: ReadonlySet<string | null | undefined>,
	wiredOutputs: ReadonlySet<string | null | undefined>
): Definition {
	const inputs = (definition.inputs ?? []).filter((port) => wiredInputs.has(port.name));
	const outputs = (definition.outputs ?? []).filter((port) => wiredOutputs.has(port.name));
	if (inputs.length === 0 && outputs.length === 0) {
		return {
			...definition,
			inputs: mainPorts(definition.inputs).slice(0, 1),
			outputs: mainPorts(definition.outputs).slice(0, 1)
		};
	}
	return { ...definition, inputs, outputs };
}

/** The label of the choice `value` of parameter `key`, as the panel lists it for this configuration. */
function optionLabel(definition: Definition, key: string, value: unknown, parameters: Record<string, unknown>): string | undefined {
	const configured = withDefaults(definition.parameters ?? [], parameters);
	const property = (definition.parameters ?? []).find(
		(parameter) => parameter.key === key && (parameter.options ?? []).length > 0 && propertyVisible(parameter, configured, String(definition.version))
	);
	return property?.options?.find((option) => option.value === value)?.label;
}

/**
 * The one line under a node's name.
 *
 * Rendered from the template the definition declares, over the node's own
 * parameters. It used to be a switch over eleven known node types with a null
 * default, so a node the editor had never seen simply had no subtitle.
 *
 * A missing parameter renders as nothing rather than as the word "undefined",
 * and a template that resolves to nothing at all yields null — an empty line is
 * honest about a node that is not configured yet, and is what the previous
 * default did deliberately.
 */
export function nodeSubtitle(node: WorkflowNode, definition: Definition): string | null {
	const template = definition.subtitle;
	if (!template) return null;

	const parameters = node.parameters ?? {};
	// The stored values are short English words ("post: message"), which is
	// what an English tile shows. In another language they are foreign ones, so
	// the choice is shown the way the panel writes it.
	const words = hasNodeCopy();
	const rendered = template.replace(/\{\{\s*\$parameter\.([A-Za-z0-9_]+)\s*\}\}/g, (_, key: string) => {
		const value = parameters[key];
		// An expression is shown as the marker rather than its template: the
		// canvas cannot resolve it, and printing the raw {{ … }} twice over
		// reads as a rendering bug.
		if (isExpression(value)) return 'ƒx';
		if (value === null || value === undefined) return '';
		// A multi-select reads as its picked choices, in the picker's words.
		if (Array.isArray(value)) {
			const options = definition.parameters?.find((parameter) => parameter.key === key)?.options ?? [];
			return value
				.filter((entry) => typeof entry === 'string' || typeof entry === 'number')
				.map((entry) => options.find((option) => option.value === String(entry))?.label ?? String(entry))
				.join(', ');
		}
		if (typeof value === 'object') return '';
		return (words && optionLabel(definition, key, value, parameters)) || String(value);
	});

	const trimmed = rendered
		// "Row/Row: Insert": some labels already name the resource the template
		// puts before them.
		.replace(/^(.+?)\s*[/:]\s*(?=\1: )/, '')
		// A template like "{{ $parameter.resource }}: {{ $parameter.operation }}"
		// with both parameters unset used to render the bare separators — a
		// Telegram tile showing a stray ":" — so leading and trailing separator
		// runs are stripped before deciding the line is empty.
		.replace(/^[\s:/|,;\-–—]+/, '')
		.replace(/[\s:/|,;\-–—]+$/, '')
		.replace(/\s+/g, ' ')
		.trim();
	return trimmed === '' || trimmed === '/' ? null : trimmed;
}
