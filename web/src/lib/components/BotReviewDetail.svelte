<script lang="ts">
	import { useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';
	import type { Snippet } from 'svelte';
	import ArrowRight from '@lucide/svelte/icons/arrow-right';
	import Head from '#lib/components/Head.svelte';
	import Section from '#lib/components/Section.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { api, unwrap, type AwaitingPull } from '#lib/api/client.js';
	import { formatDateTime } from '#lib/format.js';

	// A pull request a bot opened, waiting for an engineer to start its review in Zunft (D155):
	// QA notices a bot's change but reviews it only once a person starts it here. Work shows it in
	// its pane; the start of the review is the one decision here.
	let {
		pull,
		as = 'h2',
		keys = false,
		kicker
	}: { pull: AwaitingPull; as?: 'h1' | 'h2'; keys?: boolean; kicker?: Snippet } = $props();
	const qc = useQueryClient();
	let busy = $state(false);

	async function start() {
		busy = true;
		try {
			await unwrap(api.POST('/api/pulls/{id}/review', { params: { path: { id: pull.id } } }));
			toast.success(`Started QA's review of ${pull.repo}#${pull.number}.`);
			for (const key of ['awaiting-bot-reviews', 'review-requests', 'runs', 'cases', 'case']) {
				void qc.invalidateQueries({ queryKey: [key] });
			}
		} catch (err) {
			toast.error(err instanceof Error ? err.message : String(err));
		}
		busy = false;
	}

	// With `keys`, `a` starts the review: only where one decision is on screen.
	function onkeydown(e: KeyboardEvent) {
		if (!keys || busy || e.metaKey || e.ctrlKey || e.altKey) return;
		const t = e.target as HTMLElement;
		if (t.closest('input, textarea, select, [contenteditable], [role="dialog"]')) return;
		if (e.key === 'a') {
			e.preventDefault();
			void start();
		}
	}
</script>

<svelte:window {onkeydown} />

<div class="px-(--pad,0px) pb-4">
	<Head
		title={pull.title}
		{as}
		standing={{
			text: pull.reviewed ? 'New commits since the review' : 'Waits for its review',
			state: 'you'
		}}
		{kicker}
	>
		{#snippet meta()}
			{pull.repo}#{pull.number}, opened by <code>{pull.author}</code>. A bot's pull request is
			noticed but not reviewed on its own: it waits here until a person starts the review.
		{/snippet}
		{#snippet actions()}
			<a
				href={pull.url}
				target="_blank"
				rel="external noopener noreferrer"
				class="flex items-center gap-1 font-semibold text-primary hover:underline"
			>
				Open on GitHub <ArrowRight class="size-3.5" />
			</a>
		{/snippet}
	</Head>
</div>
<div class="flex flex-1 flex-col gap-5 px-(--pad,0px) pt-1 text-sm">
	<p class="text-[13px] leading-5 text-muted-foreground">
		{#if pull.reviewed}
			QA already reviewed an older commit of this pull request; starting the review again reviews
			the commits that came since (D146, re-review).
		{:else}
			No review was started for it yet. Starting one plans the review like any other, at the pull
			request's current head.
		{/if}
	</p>

	<Section title="The pull request" rule>
		<ul class="flex flex-col gap-1.5 text-[13px] leading-6">
			<li>
				<span class="text-muted-foreground">Repository</span>
				<code class="ml-2 rounded bg-muted px-1.5 py-0.5 font-mono text-[13px]">{pull.repo}</code>
			</li>
			<li>
				<span class="text-muted-foreground">Opened by</span>
				<code class="ml-2 rounded bg-muted px-1.5 py-0.5 font-mono text-[13px]">{pull.author}</code>
			</li>
			<li>
				<span class="text-muted-foreground">Updated</span>
				<span class="ml-2">{formatDateTime(pull.updatedAt)}</span>
			</li>
		</ul>
	</Section>

	<p class="text-[13px] leading-5 text-muted-foreground">
		QA reviews it at its head like any review, and its review then runs and posts on GitHub like a
		review a person asks for. New commits after the start are not reviewed on their own; they bring
		it back here.
	</p>

	<div class="mt-auto flex justify-end pt-4">
		<Button disabled={busy} onclick={start}>
			Start the review
			{#if keys}
				<kbd class="kbd border-white/40 bg-transparent text-primary-foreground">A</kbd>
			{/if}
		</Button>
	</div>
</div>
