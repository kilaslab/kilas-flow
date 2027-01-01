import { describe, expect, it } from 'vitest';

import type { Node } from '#lib/api/generated/models/index.js';

import { canListen, timeLeft } from './webhook-listen';

const trigger = (type: string, more: Partial<Node> = {}) => ({ id: 't', name: 'T', type, typeVersion: 1, ...more }) as Node;

describe('canListen', () => {
	it('is for triggers that are called at their own address', () => {
		expect(canListen(trigger('kilasflow.webhook'))).toBe(true);
		expect(canListen(trigger('kilasflow.slackTrigger'))).toBe(true);
		for (const type of ['kilasflow.formTrigger', 'kilasflow.chatTrigger', 'kilasflow.mcpTrigger', 'kilasflow.apiEndpoint']) expect(canListen(trigger(type))).toBe(false);
		expect(canListen(trigger('kilasflow.webhook', { disabled: true }))).toBe(false);
		expect(canListen(undefined)).toBe(false);
	});
});

describe('timeLeft', () => {
	const now = Date.parse('2027-01-01T10:00:00Z');
	it('counts minutes and seconds down to zero', () => {
		expect(timeLeft('2027-01-01T10:05:00Z', now)).toBe('5:00');
		expect(timeLeft('2027-01-01T10:00:08.2Z', now)).toBe('0:09');
		expect(timeLeft('2027-01-01T09:59:00Z', now)).toBe('0:00');
		expect(timeLeft(undefined, now)).toBe('0:00');
	});
});
