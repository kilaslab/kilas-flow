<script lang="ts">
	import { Toaster as Sonner, type ToasterProps as SonnerProps } from 'svelte-sonner';
	import Loader2Icon from '@lucide/svelte/icons/loader-2';
	import CircleCheckIcon from '@lucide/svelte/icons/circle-check';
	import OctagonXIcon from '@lucide/svelte/icons/octagon-x';
	import InfoIcon from '@lucide/svelte/icons/info';
	import TriangleAlertIcon from '@lucide/svelte/icons/triangle-alert';

	/*
	 * The one toast system (FEAT-3ykb4v AC2), mounted once in the root layout so
	 * every page and the embedded editor share it. Styled only with tokens: the
	 * overlay surface at elevation 2, the theme's text and border, and the
	 * status colours for each kind's glyph. svelte-sonner announces through its
	 * own aria-live region. Its built-in light/dark palette is not used: the
	 * tokens already follow data-theme, including an embed host's choice. The
	 * library's own dark grey for a description has no variable and comes after
	 * the utilities, so that one needs the exclamation mark.
	 */
	let { ...restProps }: SonnerProps = $props();
</script>

<Sonner
	class="toaster group"
	style="--normal-bg: var(--kf-overlay); --normal-text: var(--kf-fg); --normal-border: var(--kf-border); --border-radius: var(--kf-radius-md);"
	toastOptions={{
		classes: {
			toast: 'shadow-(--kf-shadow-2) font-sans text-sm',
			description: 'text-(--kf-fg-muted)!',
			success: '[&_[data-icon]]:text-(--kf-success)',
			error: '[&_[data-icon]]:text-(--kf-danger)',
			warning: '[&_[data-icon]]:text-(--kf-warning)',
			info: '[&_[data-icon]]:text-(--kf-info)'
		}
	}}
	{...restProps}
>
	{#snippet loadingIcon()}
		<Loader2Icon class="size-4 animate-spin" />
	{/snippet}
	{#snippet successIcon()}
		<CircleCheckIcon class="size-4" />
	{/snippet}
	{#snippet errorIcon()}
		<OctagonXIcon class="size-4" />
	{/snippet}
	{#snippet infoIcon()}
		<InfoIcon class="size-4" />
	{/snippet}
	{#snippet warningIcon()}
		<TriangleAlertIcon class="size-4" />
	{/snippet}
</Sonner>
