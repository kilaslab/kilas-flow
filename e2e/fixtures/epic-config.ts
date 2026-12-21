// FEAT-5fhj6p stage 2: the capstone's configuration, read once and purely.
//
// The capstone is the on-demand, real-credential run of the epic proofs
// against a docker IMAGE, the real Telegram Bot API, a real WAHA server and the
// npm registry. Everything about it is also provable with no credentials
// against a locally built image (`make docker`) with the third parties
// emulated (KILASFLOW_CAPSTONE_SIDES=emulated); in the real arrangement the two
// credential-gated proofs skip with a reason and a recovery command instead of
// pretending.
//
// This module is pure: it reads an env object and returns a value, so the
// machinery tests and the report can exercise the defaulting and the missing
// reasons without a docker daemon, and no test mutates process.env to do so.
//
// The variable list is the documentation contract: the docs-coverage
// guard test fails when the suite reads a KILASFLOW_CAPSTONE_ variable the
// operator page does not name.

/** The five outcomes vocabulary of the whole capstone: see recorded(). */
export const PROOF_IDS = [
	'00-artefacts',
	'01-proof1-telegram',
	'02-proof2-waha',
	'03-proof3-datastore',
	'04-proof3-isolation',
	'05-proof4-external',
	'06-corpus'
] as const;

export type ProofId = (typeof PROOF_IDS)[number];

export interface CapstoneMissing {
	reason: string;
	recovery: string;
}

export interface CapstoneConfig {
	image: string;
	/** true unless KILASFLOW_CAPSTONE_PULL=0: a local image is not pulled. */
	pull: boolean;
	/** 'tarball' packs ./sdk (the rehearsal); anything else is an npm spec. */
	sdkSpec: string;
	npmRegistry: string | null;
	pgImage: string;
	/** Keep the run's containers alive after a failure, for inspection. */
	keep: boolean;
	runId: string;
	corpusDir: string | null;
	corpusStrict: boolean;
	/**
	 * Who answers proofs 1 and 2: 'real' (the internet and the operator's
	 * credentials, the default) or 'emulated' (epic-emulators.ts on the runner:
	 * the same real-side code against emulated Telegram, model and WAHA APIs,
	 * which is what the scheduled rehearsal runs with no credentials).
	 */
	sides: 'real' | 'emulated';
	/** The cloudflared binary that opens the real run's public HTTPS addresses. */
	tunnelBinary: string;
	telegram: {
		botToken: string | null;
		chatId: string | null;
		openRouterKey: string | null;
		model: string | null;
		/** OpenAI-compatible base URL the key belongs to. */
		modelBaseUrl: string;
		/** 'signed' posts the update through the tunnel; 'operator' waits for a person. */
		inbound: 'signed' | 'operator';
	};
	waha: {
		url: string | null;
		apiKey: string | null;
		sessionA: string | null;
		sessionB: string | null;
	};
	/** null when the proof can run; otherwise why not, and how to fix it. */
	missing(proofId: string): CapstoneMissing | null;
}

function trimmed(value: string | undefined): string | null {
	if (typeof value !== 'string') return null;
	const text = value.trim();
	return text === '' ? null : text;
}

function runId(env: Record<string, string | undefined>): string {
	const explicit = trimmed(env.KILASFLOW_CAPSTONE_RUN_ID);
	if (explicit) return explicit;
	return `r${Math.random().toString(16).slice(2, 10)}`;
}

// The exact commands an operator runs to supply what a proof is missing. The
// gates.ts convention: what is missing, then the command, so the skip message
// is actionable rather than a diagnosis with no next step.
const REHEARSAL = 'KILASFLOW_CAPSTONE_IMAGE=kilasflow:latest KILASFLOW_CAPSTONE_PULL=0 KILASFLOW_CAPSTONE_SDK_SPEC=tarball make test-e2e-capstone e2e-capstone-report';
// The same run with every third party emulated: what CI's rehearsal job runs.
export const EMULATED_REHEARSAL = `KILASFLOW_CAPSTONE_SIDES=emulated ${REHEARSAL}`;

/**
 * Reads the capstone configuration. Pure: the only state it touches is the
 * object handed in, which defaults to process.env.
 */
export function readCapstoneConfig(env: Record<string, string | undefined> = process.env): CapstoneConfig {
	// The image under test is named in exactly one place, and the default is the
	// published coordinate. It deliberately does NOT fall back to the Makefile's
	// KILASFLOW_IMAGE/KILASFLOW_VERSION: those carry `git describe --always`, and
	// scripts/docker-tags.sh publishes only vX.Y.Z, vX.Y and latest — a
	// commit-derived tag is an image that can never be pulled, so a run that
	// inherited it would report "artefact missing" for a reason nobody could act
	// on. A rehearsal names its local tag explicitly (see REHEARSAL above); a
	// release run names the version tag it published.
	const image = trimmed(env.KILASFLOW_CAPSTONE_IMAGE) ?? 'ghcr.io/kilaslab/kilasflow:latest';
	const pull = trimmed(env.KILASFLOW_CAPSTONE_PULL) !== '0';
	const sdkSpec = trimmed(env.KILASFLOW_CAPSTONE_SDK_SPEC) ?? '@kilaslab/flow-sdk@latest';
	const sides = trimmed(env.KILASFLOW_CAPSTONE_SIDES) === 'emulated' ? 'emulated' : 'real';
	const config: CapstoneConfig = {
		image,
		pull,
		sdkSpec,
		npmRegistry: trimmed(env.KILASFLOW_CAPSTONE_NPM_REGISTRY),
		pgImage: trimmed(env.KILASFLOW_CAPSTONE_PG_IMAGE) ?? 'pgvector/pgvector:pg17',
		keep: trimmed(env.KILASFLOW_CAPSTONE_KEEP) === '1' || trimmed(env.KILASFLOW_CAPSTONE_KEEP) === 'true',
		runId: runId(env),
		corpusDir: trimmed(env.KILASFLOW_CORPUS_DIR),
		corpusStrict: trimmed(env.KILASFLOW_CAPSTONE_CORPUS_STRICT) === '1',
		sides,
		tunnelBinary: trimmed(env.KILASFLOW_CAPSTONE_TUNNEL) ?? 'cloudflared',
		telegram: {
			botToken: trimmed(env.KILASFLOW_CAPSTONE_TELEGRAM_BOT_TOKEN),
			chatId: trimmed(env.KILASFLOW_CAPSTONE_TELEGRAM_CHAT_ID),
			openRouterKey: trimmed(env.KILASFLOW_CAPSTONE_OPENROUTER_API_KEY),
			model: trimmed(env.KILASFLOW_CAPSTONE_MODEL),
			modelBaseUrl: (trimmed(env.KILASFLOW_CAPSTONE_MODEL_BASE_URL) ?? 'https://openrouter.ai/api/v1').replace(/\/+$/, ''),
			inbound: trimmed(env.KILASFLOW_CAPSTONE_TELEGRAM_INBOUND) === 'operator' ? 'operator' : 'signed'
		},
		waha: {
			url: trimmed(env.KILASFLOW_CAPSTONE_WAHA_URL),
			apiKey: trimmed(env.KILASFLOW_CAPSTONE_WAHA_API_KEY),
			sessionA: trimmed(env.KILASFLOW_CAPSTONE_WAHA_SESSION_A),
			sessionB: trimmed(env.KILASFLOW_CAPSTONE_WAHA_SESSION_B)
		},
		missing: () => null
	};

	config.missing = (proofId: string): CapstoneMissing | null => {
		// The emulated arrangement needs nothing an operator holds.
		if (config.sides === 'emulated') return null;
		if (proofId === '01-proof1-telegram') {
			const required: Array<[string, string | null]> = [
				['KILASFLOW_CAPSTONE_TELEGRAM_BOT_TOKEN', config.telegram.botToken],
				['KILASFLOW_CAPSTONE_TELEGRAM_CHAT_ID', config.telegram.chatId],
				['KILASFLOW_CAPSTONE_OPENROUTER_API_KEY', config.telegram.openRouterKey],
				['KILASFLOW_CAPSTONE_MODEL', config.telegram.model]
			];
			const absent = required.filter(([, value]) => value === null).map(([name]) => name);
			if (absent.length === 0 && !/^-?\d+$/.test(config.telegram.chatId ?? '')) {
				return {
					reason: 'KILASFLOW_CAPSTONE_TELEGRAM_CHAT_ID must be the numeric chat id (the reply is checked against it)',
					recovery: 'send the bot a message, read `message.chat.id` from https://api.telegram.org/bot<token>/getUpdates, and export it'
				};
			}
			if (absent.length > 0) {
				return {
					reason: `real Telegram proof needs ${absent.join(', ')} (bot token from BotFather, a chat that has started the bot, an OpenRouter key and its model id)`,
					recovery: `export ${absent.map((name) => `${name}=…`).join(' ')}, put cloudflared on PATH (or point KILASFLOW_CAPSTONE_TUNNEL at it), then run \`${REHEARSAL}\`; \`${EMULATED_REHEARSAL}\` runs the same proof against emulated APIs with no credentials`
				};
			}
			return null;
		}
		if (proofId === '02-proof2-waha') {
			const required: Array<[string, string | null]> = [
				['KILASFLOW_CAPSTONE_WAHA_URL', config.waha.url],
				['KILASFLOW_CAPSTONE_WAHA_API_KEY', config.waha.apiKey],
				['KILASFLOW_CAPSTONE_WAHA_SESSION_A', config.waha.sessionA],
				['KILASFLOW_CAPSTONE_WAHA_SESSION_B', config.waha.sessionB]
			];
			const absent = required.filter(([, value]) => value === null).map(([name]) => name);
			if (absent.length > 0) {
				return {
					reason: `real WAHA proof needs ${absent.join(', ')} (an operator-hosted WAHA server and two paired sessions)`,
					recovery: `export ${absent.map((name) => `${name}=…`).join(' ')}, put cloudflared on PATH (or point KILASFLOW_CAPSTONE_TUNNEL at it), then run \`${REHEARSAL}\`; \`${EMULATED_REHEARSAL}\` runs the same proof against emulated APIs with no credentials`
				};
			}
			return null;
		}
		return null;
	};

	return config;
}

/** The secrets a record or a report may never carry, in one place. */
export function capstoneSecrets(config: CapstoneConfig): string[] {
	return [
		config.telegram.botToken,
		config.telegram.openRouterKey,
		config.waha.apiKey,
		config.waha.url,
		config.npmRegistry,
		// Not credentials, but personal: the operator's Telegram chat and the
		// names of their WhatsApp sessions never reach a report.
		config.telegram.chatId,
		config.waha.sessionA,
		config.waha.sessionB
	].filter((value): value is string => typeof value === 'string' && value.length > 0);
}
