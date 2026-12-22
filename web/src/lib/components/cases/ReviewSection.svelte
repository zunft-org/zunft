<script lang="ts">
	import { useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import { Button } from '#lib/components/ui/button/index.js';
	import { invalidate } from '#lib/invalidate.js';
	import Ask from '#lib/components/Ask.svelte';
	import Section from '#lib/components/Section.svelte';
	import RunsList from '#lib/components/RunsList.svelte';
	import StateIcon from '#lib/components/cases/StateIcon.svelte';
	import ReviewView from '#lib/components/runs/ReviewView.svelte';
	import ReviewSplit from '#lib/components/runs/ReviewSplit.svelte';
	import { api, unwrap, type CaseGate, type CaseReview } from '#lib/api/client.js';
	import { reviewMode, runActive } from '#lib/queries.js';
	import { cn } from '#lib/utils.js';
	import { stateTone } from '#lib/present.js';

	// One review of a person's change, on its case's page: a review has no page of its own. Its
	// line says what is reviewed and where it stands; opened, it shows what was asked, QA's review
	// (unless it waits to be posted: that decision shows it, further down the page), the parts of
	// a review done in parts, and every run on it.
	let {
		r,
		gates,
		open: initial = false
	}: { r: CaseReview; gates: CaseGate[]; open?: boolean } = $props();

	const qc = useQueryClient();
	// svelte-ignore state_referenced_locally
	let open = $state(initial);
	let busy = $state(false);

	const run = $derived(r.latestRun ?? null);
	const mode = $derived(reviewMode(r));
	const postWaits = $derived(gates.some((g) => g.reviewId === r.id && g.kind === 'post'));
	// A review in parts shows its own once the final run has merged them.
	const current = $derived(
		r.review && (mode !== 'split' || r.review.splitId === r.split?.id) ? r.review : null
	);
	const short = (ref: string) => (/^[0-9a-f]{40}$/.test(ref) ? ref.slice(0, 8) : ref);

	async function again() {
		busy = true;
		try {
			await unwrap(
				api.POST('/api/review-requests/{id}/review', { params: { path: { id: r.id } } })
			);
			invalidate(qc, ['case', 'cases', 'runs']);
			toast.success('QA reviews it again.');
		} catch (err) {
			toast.error(err instanceof Error ? err.message : String(err));
		} finally {
			busy = false;
		}
	}
</script>

<details id="review-{r.id}" class="group/review scroll-mt-40 border-b border-border/60" bind:open>
	<summary
		class="-mx-2 flex list-none flex-wrap items-center gap-x-3 gap-y-0.5 rounded-md px-2 py-2.5 transition-colors hover:bg-muted [&::-webkit-details-marker]:hidden"
	>
		<ChevronRight
			class="size-4 shrink-0 text-muted-foreground transition-transform group-open/review:rotate-90"
		/>
		<span class="min-w-0 flex-[1_1_14rem] text-sm leading-5 font-medium">{r.title}</span>
		<span class="max-w-72 truncate font-mono text-xs text-muted-foreground">
			{r.repo.name} · {short(r.base)} → {short(r.head)}
		</span>
		{#if r.pullRequest}
			<!-- Whose pull request it is, in the line itself, so the description below never has to
			     trail an attribution after it (it used to, under "What was asked"). -->
			<a
				href={r.pullRequest.url}
				target="_blank"
				rel="external noopener noreferrer"
				class="flex items-center gap-1.5 rounded-full border border-border px-2.5 text-xs leading-6 text-muted-foreground transition-colors hover:border-input hover:text-foreground"
				title="Open pull request #{r.pullRequest.number} by {r.pullRequest.author}"
			>
				<b class="font-semibold text-primary">#{r.pullRequest.number}</b>
				<span class="max-w-40 truncate">{r.pullRequest.author}</span>
				{#if r.pullRequest.state !== 'open'}
					<span class="whitespace-nowrap">· {r.pullRequest.state}</span>
				{/if}
			</a>
		{/if}
		<span
			class={cn(
				'flex items-center gap-1.5 text-[13px] leading-5',
				stateTone[r.state],
				r.state === 'you' && 'font-semibold'
			)}
		>
			<StateIcon state={r.state} />{r.status}
		</span>
	</summary>

	<div class="flex flex-col gap-5 pt-1 pb-6 pl-7">
		{#if r.description}<Ask text={r.description} label="What was asked" />{/if}

		{#if current?.uncovered.length}
			<div class="border-l-2 border-warning pl-4 text-sm leading-6">
				<p class="font-medium">
					{current.uncovered.length}
					{current.uncovered.length === 1
						? 'file was not reviewed: the runs of its part'
						: 'files were not reviewed: the runs of their part'} failed twice.
				</p>
				<p class="font-mono text-xs leading-5 break-all text-muted-foreground">
					{current.uncovered.join(', ')}
				</p>
			</div>
		{/if}

		{#if mode === 'split' && r.split?.status === 'running'}
			<!-- While a split runs, the parts panel below is the review; a section that only says
			     "the change is too large, so it is reviewed in parts" would repeat the line above.
			     The review appears here once the final run has merged them. -->
		{:else}
			<Section title="The review">
				{#if postWaits}
					<p class="text-sm leading-6 text-muted-foreground">
						It waits to be posted: the decision further down shows it, and lets you change it first.
					</p>
				{:else if mode === 'planning'}
					<p class="flex items-center gap-2 text-sm leading-6 text-muted-foreground">
						<LoaderCircle class="size-4 animate-spin" aria-hidden="true" />
						Planning the review: the worker counts the change to decide between one QA run and a review
						in parts.
					</p>
				{:else if current}
					<ReviewView review={current} />
				{:else if mode === 'split'}
					<p class="text-sm leading-6 [overflow-wrap:anywhere] text-destructive">
						No review{r.split?.error ? `: ${r.split.error}` : '.'}
					</p>
				{:else if run && runActive(run.status)}
					<p class="text-sm leading-6 text-muted-foreground">
						QA is reviewing the change. This page updates by itself; the run shows each step.
					</p>
				{:else if run}
					<p class="text-sm leading-6 [overflow-wrap:anywhere] text-destructive">
						The run ended without a review{run.error ? `: ${run.error}` : '.'}
					</p>
				{:else}
					<p class="text-sm leading-6 text-muted-foreground">QA hasn't started on it yet.</p>
				{/if}
			</Section>
		{/if}

		{#if mode === 'split' && r.split}
			<ReviewSplit item={r.split} requestId={r.id} onAgain={again} {busy} />
		{/if}

		{#if r.runs?.length}
			<!-- The runs that led here are history, one fold, as a decided stage's runs are; a list
			     in the open repeated the parts' statuses and durations. -->
			<details class="text-sm">
				<summary class="cursor-pointer font-medium text-primary hover:underline">
					The runs that produced this · {r.runs.length}
				</summary>
				<div class="mt-1 border-l-2 border-border/60 pl-3">
					<RunsList runs={r.runs} />
				</div>
			</details>
		{/if}

		{#if mode === 'run'}
			<div>
				<Button
					size="sm"
					variant="outline"
					disabled={busy || runActive(run?.status)}
					onclick={again}
				>
					Review again
				</Button>
			</div>
		{/if}
	</div>
</details>
