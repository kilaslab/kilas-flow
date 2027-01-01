import type { Node } from '#lib/api/generated/models/index.js';

import { API_ENDPOINT_NODE_TYPE, CHAT_TRIGGER_NODE_TYPE } from './webhook-address';

/** Triggers that answer with a protocol or an address of their own, which one kept request says nothing about. */
const NEVER = new Set([API_ENDPOINT_NODE_TYPE, CHAT_TRIGGER_NODE_TYPE, 'kilasflow.formTrigger', 'kilasflow.mcpTrigger']);

/** Whether a trigger can wait for one real request. The server has the last word (webhook.Registry.Listens). */
export function canListen(trigger: Node | undefined): boolean {
	return Boolean(trigger) && !trigger?.disabled && !NEVER.has(trigger!.type);
}

/** "4:05": what is left of a wait, never below zero. */
export function timeLeft(expiresAt: string | undefined, now: number): string {
	const seconds = Math.max(0, Math.ceil((Date.parse(expiresAt ?? '') - now) / 1000) || 0);
	return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;
}
