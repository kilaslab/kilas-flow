<script lang="ts">
	import { Dialog as DialogPrimitive } from "bits-ui";
	import XIcon from '@lucide/svelte/icons/x';
	import { Button } from "#lib/components/ui/button/index.js";
	import { cn, type WithoutChildrenOrChild } from "#lib/utils.js";
	import * as m from '#lib/paraglide/messages.js';
	import * as Dialog from "./index.js";
	import DialogPortal from "./dialog-portal.svelte";
	import { openingPress } from "../opening-press.js";
	import type { Snippet } from "svelte";
	import type { ComponentProps } from "svelte";

	let {
		ref = $bindable(null),
		class: className,
		portalProps,
		children,
		onInteractOutside,
		showCloseButton = true,
		overlayClass,
		size = 'sm',
		...restProps
	}: WithoutChildrenOrChild<DialogPrimitive.ContentProps> & {
		portalProps?: WithoutChildrenOrChild<ComponentProps<typeof DialogPortal>>;
		children: Snippet;
		showCloseButton?: boolean;
		/** Classes for this dialog's own overlay, such as a higher layer. */
		overlayClass?: string;
		/**
		 * The width step (FEAT-3ykb4v AC3): sm 400px for a question or a short
		 * form, md 560px for a full form, lg 720px for a viewer or an editor.
		 */
		size?: 'sm' | 'md' | 'lg';
	} = $props();

	const press = openingPress();
	$effect(() => {
		if (ref) press.opened();
	});

	const WIDTH = { sm: 'sm:max-w-(--kf-dialog-sm)', md: 'sm:max-w-(--kf-dialog-md)', lg: 'sm:max-w-(--kf-dialog-lg)' } as const;
</script>

<DialogPortal {...portalProps}>
	<Dialog.Overlay class={overlayClass} onmousedown={press.backdrop} />
	<DialogPrimitive.Content
		bind:ref
		data-slot="dialog-content"
		class={cn(
			"nokey grid grid-cols-[minmax(0,1fr)] max-h-[calc(100dvh-2rem)] max-w-[calc(100%-2rem)] gap-4 overflow-x-hidden overflow-y-auto overscroll-contain rounded-xl bg-popover p-4 text-sm text-popover-foreground shadow-(--kf-shadow-3) data-open:duration-(--kf-dur-panel) data-open:ease-(--kf-ease-out) data-closed:duration-(--kf-dur-exit) data-closed:ease-(--kf-ease-in) data-open:animate-in data-open:fade-in-0 data-open:zoom-in-95 data-closed:animate-out data-closed:fade-out-0 data-closed:zoom-out-95 fixed top-1/2 left-1/2 z-50 w-full -translate-x-1/2 -translate-y-1/2 focus-region",
			WIDTH[size],
			className
		)}
		{...restProps}
		onInteractOutside={press.outside(onInteractOutside)}
	>
		{@render children?.()}
		{#if showCloseButton}
			<DialogPrimitive.Close data-slot="dialog-close">
				{#snippet child({ props })}
					<Button variant="ghost" class="absolute top-2 right-2" size="icon" {...props}>
						<XIcon  />
						<span class="sr-only">{m.common_close()}</span>
					</Button>
				{/snippet}
			</DialogPrimitive.Close>
		{/if}
	</DialogPrimitive.Content>
</DialogPortal>
