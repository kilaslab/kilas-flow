import { tick } from 'svelte';

import { fieldErrors, message } from '#lib/api/http.js';
import { localizeServerMessage } from '#lib/workflow-editor/server-messages.js';

/**
 * Where a form's refusals are shown: under the field each is about, or in the
 * form's own alert when it is about no field the form has (FEAT-tjcr13).
 *
 * Every dashboard form used to keep one string and print it at the foot of the
 * dialog, whatever it was about, until the next submit. That is how a message
 * about the cron expression came to sit beside the Save button, and how it
 * stayed there after the expression had been fixed. This holds the same
 * failure per field instead, and forgets a field's error when that field is
 * edited.
 *
 * A field is named by its path in the request body (`cron`, `name`,
 * `workflowId`), which is how the server locates a refusal, so a form lists
 * the paths it has an input for and nothing has to translate between the two.
 */
export class FormErrors<Field extends string> {
	readonly #known: readonly Field[] | (() => readonly Field[]);
	#fields = $state<Partial<Record<Field, string>>>({});
	#form = $state<string | null>(null);

	/**
	 * `known` is the paths the form has an input for. A form whose inputs
	 * depend on a choice made in it (the credential form's fields follow the
	 * type) passes a function, read each time a failure is placed.
	 */
	constructor(known: readonly Field[] | (() => readonly Field[])) {
		this.#known = known;
	}

	/** The refusal to show in the form's alert, when it belongs to no field. */
	get form(): string | null {
		return this.#form;
	}

	/** The refusal to show under a field. */
	of(field: Field): string | undefined {
		return this.#fields[field];
	}

	/** Forgets everything: a dialog opening, or a submit starting. */
	reset(): void {
		this.#fields = {};
		this.#form = null;
	}

	/** A refusal the form found by itself, before asking the server. */
	set(field: Field, text: string): void {
		this.#fields = { ...this.#fields, [field]: text };
	}

	/** A refusal that is about the form as a whole. */
	setForm(text: string): void {
		this.#form = text;
	}

	/**
	 * Places a failed request. Each refusal the server located on a field this
	 * form has goes under that field. When it located none here — the failure
	 * is about something else, or is not a validation failure at all — the one
	 * sentence message() allows goes in the form's alert. The two are never
	 * shown together: the detail of a located refusal is the same sentence, or
	 * the validator's "validation failed", and neither adds anything beside
	 * the field.
	 */
	fail(error: unknown): void {
		const placed: Partial<Record<Field, string>> = {};
		const inputs = typeof this.#known === 'function' ? this.#known() : this.#known;
		for (const [path, text] of Object.entries(fieldErrors(error))) {
			// A refusal inside a field (`tags[2]`, `settings.timezone`) is that
			// field's: the form has one input for the whole of it.
			const field = inputs.find((known) => path === known || path.startsWith(`${known}[`) || path.startsWith(`${known}.`));
			if (field && placed[field] === undefined) placed[field] = localizeServerMessage(text);
		}
		this.#fields = placed;
		this.#form = Object.keys(placed).length === 0 ? localizeServerMessage(message(error)) : null;
	}

	/**
	 * Called when a field is edited. Its own error goes, because the value it
	 * was about is no longer the value; the form's alert goes too, because it
	 * was about a submit the person is now changing.
	 */
	clear(field: Field): void {
		if (this.#fields[field] !== undefined) {
			const rest = { ...this.#fields };
			delete rest[field];
			this.#fields = rest;
		}
		this.#form = null;
	}

	/** Whether any field is refused, so a submit can stop before the request. */
	get blocked(): boolean {
		return Object.keys(this.#fields).length > 0;
	}
}

/**
 * The ids a field is described by: its error first, then its hint, leaving out
 * whichever is not on screen. A screen reader reads them in this order after
 * the label, so the refusal is heard before the rule it broke.
 */
export function describedBy(...ids: Array<string | false | null | undefined>): string | undefined {
	return ids.filter(Boolean).join(' ') || undefined;
}

/**
 * Moves focus to the first refused field of a form after a failed submit.
 *
 * It waits for the DOM to carry the new `aria-invalid`, then focuses the first
 * such control in document order. Focus is what announces the error: the
 * field's `aria-describedby` points at it, so a screen reader reads label,
 * value and refusal once, and the error needs no live region of its own.
 */
export async function focusFirstInvalid(form: HTMLElement | null | undefined): Promise<void> {
	await tick();
	form?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
}
