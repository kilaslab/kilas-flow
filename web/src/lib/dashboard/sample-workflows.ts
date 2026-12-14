/**
 * The sample workflows the empty workflow list offers (FEAT-p01rcw).
 *
 * Each document in `#lib/samples` is sent to `create-workflow` exactly as it is
 * stored, and the Go suite creates every file in that directory through the API
 * (internal/skills TestEveryBundledSampleWorkflowIsAccepted), so a sample that
 * stops validating fails a test instead of a first run. Only the card's title
 * and description are copy; the workflow keeps the name its document carries.
 */
import type { WorkflowDocumentInput } from '#lib/api/generated/models/index.js';
import * as m from '#lib/paraglide/messages.js';
import ollamaChatAgent from '#lib/samples/ollama-chat-agent.json';
import runByHand from '#lib/samples/run-by-hand.json';
import webhookGreeting from '#lib/samples/webhook-greeting.json';

export interface SampleWorkflow {
	/** The document's file name in `#lib/samples`, without `.json`. */
	key: string;
	document: WorkflowDocumentInput;
	title: () => string;
	description: () => string;
}

export const sampleWorkflows: SampleWorkflow[] = [
	{
		key: 'run-by-hand',
		document: runByHand as WorkflowDocumentInput,
		title: m.workflows_sample_manual_title,
		description: m.workflows_sample_manual_description
	},
	{
		key: 'webhook-greeting',
		document: webhookGreeting as WorkflowDocumentInput,
		title: m.workflows_sample_webhook_title,
		description: m.workflows_sample_webhook_description
	},
	{
		key: 'ollama-chat-agent',
		document: ollamaChatAgent as WorkflowDocumentInput,
		title: m.workflows_sample_ollama_title,
		description: m.workflows_sample_ollama_description
	}
];
