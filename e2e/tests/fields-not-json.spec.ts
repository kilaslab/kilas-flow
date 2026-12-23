import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';
import { expectSelectValue, pickOption, selectList } from '../helpers/styled-select';

// Google Docs' actions, Discord's embeds and an output parser's schema were
// JSON to write by hand. They are forms now over the same stored value, on a
// desktop in English and on a phone in Indonesian.

const looks = [
	{
		name: 'English, 1440 px', locale: 'en', size: { width: 1440, height: 900 },
		words: { delete: 'Delete', object: 'Hello', title: 'Title', rawJSON: 'Raw JSON', boolean: 'Boolean', list: 'Array', schemaView: 'JSON Schema', fieldsView: 'Fields', remove: 'Remove', required: (name: string) => `Required: ${name}`, notForm: 'the form can’t show', name: (at: number) => `Name of Answer field ${at}`, holds: (at: number) => `Description of Answer field ${at}`, type: (at: number) => `Type of Answer field ${at}` }
	},
	{
		name: 'Indonesian, 390 px', locale: 'id', size: { width: 390, height: 844 },
		words: { delete: 'Hapus', object: 'Halo', title: 'Judul', rawJSON: 'JSON langsung', boolean: 'Ya atau tidak', list: 'Daftar', schemaView: 'JSON Schema', fieldsView: 'Field', remove: 'Hapus', required: (name: string) => `Wajib: ${name}`, notForm: 'tidak bisa ditampilkan formulir', name: (at: number) => `Nama Jawaban field ${at}`, holds: (at: number) => `Deskripsi Jawaban field ${at}`, type: (at: number) => `Tipe Jawaban field ${at}` }
	}
] as const;

async function stored(baseURL: string, id: string): Promise<any> {
	const body = await (await fetch(`${baseURL}/api/v1/workflows/${id}`)).json();
	return body.latestVersion.document.nodes[0].parameters;
}

const field = (page: Page, key: string) => page.locator(`[data-field="${key}"]`);
const rows = (page: Page, key: string) => field(page, key).locator('[data-row]');
const inRow = (page: Page, key: string, row: number, name: string) => rows(page, key).nth(row).locator(`[data-field="${name}"]`);

for (const look of looks) {
	test.describe(look.name, () => {
		test.use({ viewport: look.size });

		async function open(page: Page, baseURL: string, type: string, parameters: Record<string, unknown>, typeVersion = 1): Promise<string> {
			const workflow = await createWorkflow(baseURL, {
				schemaVersion: 1,
				name: 'Fields',
				nodes: [{ id: 'node', name: 'Node', type, typeVersion, position: { x: 0, y: 0 }, parameters }],
				connections: [],
				settings: {}
			} as any);
			await page.addInitScript((locale) => localStorage.setItem('kilasflow.locale', locale), look.locale);
			await page.goto(`${baseURL}/app/workflows/${workflow.id}`);
			await page.locator('.svelte-flow__node[data-id="node"]').click();
			return workflow.id;
		}

		/** Saves from the keyboard and waits until the server has what `ready` looks for. */
		async function save(page: Page, baseURL: string, id: string, ready: (parameters: any) => unknown): Promise<any> {
			await page.keyboard.press('ControlOrMeta+s');
			await expect.poll(async () => Boolean(ready(await stored(baseURL, id)))).toBe(true);
			return stored(baseURL, id);
		}

		test('a Google Docs update is a list of actions', async ({ page, server }) => {
			// The first action was imported, and the write control typed as JSON.
			const imported = { action: 'insert', locationChoice: 'location', index: 5, text: '={{ $json.who }}' };
			const id = await open(page, server.baseURL, 'kilasflow.googleDocs', {
				operation: 'update', documentURL: 'doc1',
				actionsUi: JSON.stringify({ actionFields: [imported] }),
				updateFields: { writeControlObject: '{"control":"targetRevisionId","value":"r1"}' }
			});
			await expect(rows(page, 'actionsUi')).toHaveCount(1);
			await expect(inRow(page, 'actionsUi', 0, 'text').getByRole('combobox')).toHaveValue('{{ $json.who }}');
			await expect(field(page, 'updateFields').locator('[data-field="value"] input')).toHaveValue('r1');

			await field(page, 'actionsUi').locator(':scope > div > button').last().click();
			await expect(rows(page, 'actionsUi')).toHaveCount(2);
			await inRow(page, 'actionsUi', 1, 'text').locator('textarea').fill(look.words.object);
			// What is acted on follows the action.
			await pickOption(page, inRow(page, 'actionsUi', 1, 'action').getByRole('combobox'), look.words.delete);
			await expectSelectValue(inRow(page, 'actionsUi', 1, 'object').getByRole('combobox'), 'contentRange');
			await inRow(page, 'actionsUi', 1, 'object').getByRole('combobox').click();
			await expect(selectList(page).getByRole('option')).toHaveCount(1);
			await selectList(page).getByRole('option').click();
			await expect(inRow(page, 'actionsUi', 1, 'text')).toHaveCount(0);
			await inRow(page, 'actionsUi', 1, 'startIndex').locator('input').fill('2');
			await inRow(page, 'actionsUi', 1, 'endIndex').locator('input').fill('9');
			await field(page, 'updateFields').locator('[data-field="value"] input').fill('r2');

			const parameters = await save(page, server.baseURL, id, (now) => now.updateFields.writeControlObject.value === 'r2');
			expect(parameters.actionsUi.actionFields[0]).toEqual(imported);
			expect(parameters.actionsUi.actionFields[1]).toMatchObject({ action: 'delete', object: 'contentRange', startIndex: 2, endIndex: 9 });
			expect(parameters.updateFields).toEqual({ writeControlObject: { control: 'targetRevisionId', value: 'r2' } });
		});

		test('Discord embeds are cards with fields, or JSON', async ({ page, server }) => {
			const raw = { inputMethod: 'json', json: '{"title":"Raw"}' };
			const id = await open(page, server.baseURL, 'kilasflow.discord', { content: 'Hi', embeds: { values: [{ title: 'Release', color: 65280 }, raw] } }, 2);
			await expect(inRow(page, 'embeds', 0, 'title').locator('input')).toHaveValue('Release');
			await expect(inRow(page, 'embeds', 0, 'color').locator('input').last()).toHaveValue('#00ff00');
			await expect(inRow(page, 'embeds', 1, 'json').locator('textarea')).toHaveValue('{"title":"Raw"}');
			await expect(inRow(page, 'embeds', 1, 'title')).toHaveCount(0);

			await inRow(page, 'embeds', 0, 'title').getByLabel(look.words.title, { exact: true }).fill('Release 2');
			await inRow(page, 'embeds', 0, 'color').locator('input[type="color"]').fill('#5865f2');
			let parameters = await save(page, server.baseURL, id, (now) => now.embeds.values[0].color === '#5865f2');
			expect(parameters.embeds).toEqual({ values: [{ title: 'Release 2', color: '#5865f2' }, raw] });

			await field(page, 'embeds').locator(':scope > div > button').last().click();
			await pickOption(page, inRow(page, 'embeds', 2, 'inputMethod').getByRole('combobox'), look.words.rawJSON);
			await inRow(page, 'embeds', 2, 'json').locator('textarea').fill('[{"title":"A"},{"title":"B"}]');
			parameters = await save(page, server.baseURL, id, (now) => now.embeds.values[2]?.json);
			expect(parameters.embeds.values[2]).toMatchObject({ inputMethod: 'json', json: [{ title: 'A' }, { title: 'B' }] });
		});

		test('embeds the form cannot show stay JSON until they fit it', async ({ page, server }) => {
			const id = await open(page, server.baseURL, 'kilasflow.discord', { content: 'Hi', embeds: { values: 'one' } }, 2);
			const embeds = field(page, 'embeds');
			await expect(embeds.locator('[data-outside-form]')).toContainText(look.words.notForm);
			const box = embeds.locator('textarea');
			await box.fill('{"values":[{"title":"Fits"}]}');
			// The box stays under the person typing in it.
			await expect(box).toBeFocused();
			const parameters = await save(page, server.baseURL, id, (now) => Array.isArray(now.embeds.values));
			expect(parameters.embeds).toEqual({ values: [{ title: 'Fits' }] });
			await box.blur();
			await expect(inRow(page, 'embeds', 0, 'title').locator('input')).toHaveValue('Fits');
			await expect(embeds.locator('[data-outside-form]')).toHaveCount(0);
		});

		test('a whole list can be an expression, and its text survives the switch', async ({ page, server }) => {
			const id = await open(page, server.baseURL, 'kilasflow.discord', { content: 'Hi', embeds: { mode: 'expression', value: '{{ $json.embeds }}' } }, 2);
			const embeds = field(page, 'embeds');
			// The list's own switch; its rows have theirs below it.
			const toggle = embeds.locator('[data-mode-toggle]').first();
			await expect(embeds.getByRole('combobox')).toHaveValue('{{ $json.embeds }}');

			await toggle.click();
			await expect(embeds.locator('[data-outside-form]')).toBeVisible();
			await expect(embeds.locator('textarea')).toHaveValue('{{ $json.embeds }}');
			let parameters = await save(page, server.baseURL, id, (now) => typeof now.embeds === 'string');
			expect(parameters.embeds).toBe('{{ $json.embeds }}');

			// Emptied, it is the form again, and the form can still become an
			// expression that is typed from nothing.
			await embeds.locator('textarea').fill('');
			await embeds.locator('textarea').blur();
			await expect(embeds.locator('[data-rows]')).toBeVisible();
			await toggle.click();
			await embeds.getByRole('combobox').click();
			await page.keyboard.type('{{ $json.cards }}');
			await expect(embeds.getByRole('combobox')).toHaveValue('{{ $json.cards }}');
			parameters = await save(page, server.baseURL, id, (now) => now.embeds?.value === '{{ $json.cards }}');
			expect(parameters.embeds).toEqual({ mode: 'expression', value: '{{ $json.cards }}' });
		});

		test('a row that is removed leaves the others and the keyboard where they are', async ({ page, server }) => {
			// "table" is no choice here: an action somebody wrote by hand is kept.
			const table = { action: 'insert', object: 'table', text: 'kept' };
			const id = await open(page, server.baseURL, 'kilasflow.googleDocs', {
				operation: 'update', documentURL: 'doc1',
				actionsUi: { actionFields: [{ action: 'delete', object: 'contentRange', startIndex: 2, endIndex: 5 }, table] }
			});
			await expect(rows(page, 'actionsUi')).toHaveCount(2);
			await rows(page, 'actionsUi').first().locator('[data-remove-row]').click();
			await expect(rows(page, 'actionsUi')).toHaveCount(1);
			await expect(rows(page, 'actionsUi').first().locator('[data-remove-row]')).toBeFocused();
			const parameters = await save(page, server.baseURL, id, (now) => now.actionsUi.actionFields.length === 1);
			expect(parameters.actionsUi.actionFields).toEqual([table]);
			await rows(page, 'actionsUi').first().locator('[data-remove-row]').click();
			await expect(field(page, 'actionsUi').locator('[data-rows] > button')).toBeFocused();
		});

		test('emptying the only name keeps its field, and removing one keeps the keyboard', async ({ page, server }) => {
			for (const schema of ['{"properties":{"mood":{"type":"string","enum":["good","bad"]}},"type":"object"}', { properties: { mood: { type: 'string', enum: ['good', 'bad'] } }, type: 'object' }]) {
				const id = await open(page, server.baseURL, 'kilasflow.outputParser', { schemaType: 'jsonSchema', jsonSchema: schema });
				const answer = field(page, 'jsonSchema');
				const name = answer.getByLabel(look.words.name(1), { exact: true });
				await expect(name).toHaveValue('mood');
				await name.fill('');
				await expect(answer.locator('[data-schema-problem="unnamed"]')).toBeVisible();
				await expect(name).toBeFocused();
				await page.keyboard.type('feeling');
				await expect(name).toHaveValue('feeling');
				const parameters = await save(page, server.baseURL, id, (now) => JSON.stringify(now.jsonSchema).includes('feeling'));
				expect(typeof parameters.jsonSchema).toBe(typeof schema);
				const kept = typeof schema === 'string' ? JSON.parse(parameters.jsonSchema) : parameters.jsonSchema;
				expect(kept).toEqual({ type: 'object', properties: { feeling: { type: 'string', enum: ['good', 'bad'] } } });
			}

			await open(page, server.baseURL, 'kilasflow.outputParser', { schemaType: 'jsonSchema', jsonSchema: '{"type":"object","properties":{"mood":{"type":"string"},"topic":{"type":"string"}},"required":["topic"]}' });
			const answer = field(page, 'jsonSchema');
			await expect(answer.getByRole('checkbox', { name: look.words.required('mood'), exact: true })).not.toBeChecked();
			await expect(answer.getByRole('checkbox', { name: look.words.required('topic'), exact: true })).toBeChecked();
			await answer.getByRole('button', { name: `${look.words.remove} mood`, exact: true }).click();
			await expect(answer.getByRole('button', { name: `${look.words.remove} topic`, exact: true })).toBeFocused();
			await page.keyboard.press('Enter');
			await expect(answer.locator('[data-schema-row]')).toHaveCount(0);
			await expect(answer.locator(':focus')).toHaveCount(1);
		});

		test('Escape closes an open list, not the panel it is in', async ({ page, server }) => {
			await open(page, server.baseURL, 'kilasflow.discord', { content: 'Hi' }, 2);
			const connection = field(page, 'authentication').getByRole('combobox');
			await connection.click();
			await expect(selectList(page)).toBeVisible();
			await page.keyboard.press('Escape');
			await expect(selectList(page)).toBeHidden();
			await expect(connection).toBeVisible();
			await expect(connection).toBeFocused();
			if (look.size.width < 1024) {
				// The panel is a dialog of its own here, and the next press is for it.
				await page.keyboard.press('Escape');
				await expect(connection).toHaveCount(0);
			}
		});

		test('an output parser is a list of fields', async ({ page, server }) => {
			const id = await open(page, server.baseURL, 'kilasflow.outputParser', {});
			const answer = field(page, 'jsonSchema');
			await expect(field(page, 'exampleJson')).toHaveCount(0);
			const add = answer.getByTestId('schema-editor').locator(':scope > div').last().locator(':scope > button');

			await add.click();
			// The keyboard is in the new field's name.
			await expect(answer.getByLabel(look.words.name(1), { exact: true })).toBeFocused();
			await page.keyboard.type('topic');
			await answer.getByLabel(look.words.holds(1), { exact: true }).fill('What it is about');
			await add.click();
			await page.keyboard.type('topic');
			await expect(answer.locator('[data-schema-problem="repeated"]')).toBeVisible();
			await page.keyboard.press('ControlOrMeta+a');
			await page.keyboard.type('urgent');
			await expect(answer.locator('[data-schema-problem]')).toHaveCount(0);
			await pickOption(page, answer.getByLabel(look.words.type(2), { exact: true }), look.words.boolean);
			await answer.locator('[data-schema-row]').nth(1).getByRole('checkbox').uncheck();
			await add.click();
			await page.keyboard.type('tags');
			await pickOption(page, answer.getByLabel(look.words.type(3), { exact: true }), look.words.list);

			const parameters = await save(page, server.baseURL, id, (now) => now.jsonSchema?.includes('array'));
			expect(JSON.parse(parameters.jsonSchema)).toEqual({
				type: 'object',
				properties: { topic: { type: 'string', description: 'What it is about' }, urgent: { type: 'boolean' }, tags: { type: 'array', items: { type: 'string' } } },
				required: ['topic', 'tags']
			});

			// The other view is the schema itself, and both edit the one value.
			await answer.getByRole('button', { name: look.words.schemaView, exact: true }).click();
			await expect(answer.locator('textarea')).toHaveValue(parameters.jsonSchema);
			await answer.locator('textarea').fill('{"type":"object","properties":{"mood":{"type":"string","enum":["good","bad"]}}}');
			await answer.getByRole('button', { name: look.words.fieldsView, exact: true }).click();
			await expect(answer.getByLabel(look.words.name(1), { exact: true })).toHaveValue('mood');
			await expect(answer.locator('[data-schema-unshown]')).toContainText('enum');
			await answer.getByLabel(look.words.holds(1), { exact: true }).fill('How it reads');
			const edited = await save(page, server.baseURL, id, (now) => now.jsonSchema.includes('How it reads'));
			expect(JSON.parse(edited.jsonSchema)).toEqual({ type: 'object', properties: { mood: { type: 'string', enum: ['good', 'bad'], description: 'How it reads' } } });
		});

		test('a saved schema that is an object, or no list of fields, is kept', async ({ page, server }) => {
			const schema = { type: 'object', title: 'Order', properties: { order: { type: 'object', properties: { total: { type: 'number', minimum: 0 } } } }, required: ['order'] };
			const id = await open(page, server.baseURL, 'kilasflow.outputParser', { schemaType: 'jsonSchema', jsonSchema: schema });
			const answer = field(page, 'jsonSchema');
			await expect(answer.locator('[data-schema-row] [data-schema-row] input').first()).toHaveValue('total');
			await answer.locator('[data-schema-row] [data-schema-row] input').first().fill('sum');
			const parameters = await save(page, server.baseURL, id, (now) => now.jsonSchema.properties.order.properties.sum);
			expect(parameters.jsonSchema).toEqual({ ...schema, properties: { order: { type: 'object', properties: { sum: { type: 'number', minimum: 0 } } } } });

			// An item list's item can be plain text, which is what an import brings.
			await open(page, server.baseURL, 'kilasflow.outputParser', { schemaType: 'itemList', jsonSchema: '{"type":"string"}' });
			await expectSelectValue(answer.getByTestId('schema-editor').getByRole('combobox'), 'string');
			await open(page, server.baseURL, 'kilasflow.outputParser', { schemaType: 'jsonSchema', jsonSchema: '{"type":"object","properties":{},"required":["gone"]}' });
			await expect(answer.locator('textarea')).toHaveValue('{"type":"object","properties":{},"required":["gone"]}');
			await expect(answer.getByRole('button', { name: look.words.fieldsView, exact: true })).toBeDisabled();
		});
	});
}
