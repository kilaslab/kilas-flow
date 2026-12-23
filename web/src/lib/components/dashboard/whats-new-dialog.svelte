<script lang="ts">
	import ExternalLink from '@lucide/svelte/icons/external-link';

	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { inlineParts, type ChangelogRelease } from '#lib/dashboard/changelog.js';
	import { CHANGELOG_URL } from '#lib/dashboard/help-links.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * What's new (FEAT-p01rcw): the newest release of CHANGELOG.md, as the build
	 * read it (`__KF_CHANGELOG__`, see vite.config.ts). The entries are the
	 * changelog's own English text, so nothing here is a hand-kept copy; each
	 * section shows its newest entries and the link carries the rest.
	 */
	let { open = $bindable(false) }: { open?: boolean } = $props();

	const release: ChangelogRelease | null = __KF_CHANGELOG__;

	const heading = $derived.by(() => {
		if (!release) return null;
		if (release.version.toLowerCase() === 'unreleased') return m.nav_whats_new_unreleased();
		return release.date
			? m.nav_whats_new_release_dated({ version: release.version, date: release.date })
			: m.nav_whats_new_release({ version: release.version });
	});
</script>

{#snippet inline(text: string)}
	{#each inlineParts(text) as part, index (index)}
		{#if part.kind === 'code'}
			<code class="rounded bg-muted px-1 font-mono text-2xs break-words">{part.text}</code>
		{:else if part.kind === 'strong'}
			<strong class="font-medium text-foreground">{part.text}</strong>
		{:else if part.kind === 'em'}
			<em>{part.text}</em>
		{:else if part.kind === 'link'}
			<a href={part.href} target="_blank" rel="noreferrer" class="underline underline-offset-2 hover:text-foreground">{part.text}</a>
		{:else}
			{part.text}
		{/if}
	{/each}
{/snippet}

<Dialog.Root bind:open>
	<Dialog.Content aria-describedby="whats-new-description" size="lg" class="max-h-[85vh] overflow-y-auto">
		<Dialog.Header>
			<Dialog.Title>{m.nav_help_whats_new()}</Dialog.Title>
			<Dialog.Description id="whats-new-description">{m.nav_whats_new_description()}</Dialog.Description>
		</Dialog.Header>
		{#if release}
			<!-- The changelog is written in English whatever the interface language is. -->
			<div lang="en" class="grid gap-4">
				<!--
					The link sits above the entries, not in a footer: the dialog's focus
					lands on its first focusable element, and one at the bottom would
					open the dialog scrolled past everything it has to say.
				-->
				<div class="flex flex-wrap items-center justify-between gap-2">
					<p class="text-xs font-medium text-muted-foreground">{heading}</p>
					<Button variant="outline" size="xs" href={CHANGELOG_URL} target="_blank" rel="noreferrer">
						{m.nav_whats_new_full()}
						<ExternalLink aria-hidden="true" />
						<span class="sr-only">{m.nav_help_opens_new_tab()}</span>
					</Button>
				</div>
				{#each release.sections as section (section.title)}
					<section aria-labelledby="whats-new-{section.title}">
						<h3 id="whats-new-{section.title}" class="text-sm font-semibold tracking-tight">{section.title}</h3>
						<ul class="mt-2 grid list-disc gap-2 pl-4 text-xs leading-5 text-muted-foreground">
							{#each section.items as item, index (index)}
								<li>
									{@render inline(item.text)}
									{#if item.details.length > 0}
										<ul class="mt-1 grid list-disc gap-1 pl-4">
											{#each item.details as detail, detailIndex (detailIndex)}
												<li>{@render inline(detail)}</li>
											{/each}
										</ul>
									{/if}
								</li>
							{/each}
						</ul>
						{#if section.earlier > 0}
							<p class="mt-2 text-xs">
								<a href={CHANGELOG_URL} target="_blank" rel="noreferrer" class="text-muted-foreground underline underline-offset-2 hover:text-foreground">
									{m.nav_whats_new_earlier({ count: section.earlier })}
									<span class="sr-only">{m.nav_help_opens_new_tab()}</span>
								</a>
							</p>
						{/if}
					</section>
				{/each}
			</div>
		{:else}
			<p class="text-sm text-muted-foreground">{m.nav_whats_new_empty()}</p>
		{/if}
	</Dialog.Content>
</Dialog.Root>
