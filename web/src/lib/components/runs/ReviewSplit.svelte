<script lang="ts">
	import { useQueryClient } from '@tanstack/svelte-query';
	import { resolve } from '$app/paths';
	import { toast } from 'svelte-sonner';
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import Check from '@lucide/svelte/icons/check';
	import X from '@lucide/svelte/icons/x';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import Verdict from '#lib/components/runs/Verdict.svelte';
	import { api, unwrap, type ReviewSplit, type ReviewPart } from '#lib/api/client.js';
	import { formatDuration } from '#lib/format.js';
	import { cn } from '#lib/utils.js';

	// The work organizer's job file of a review in parts: the plan, each part's run and result,
	// the synthesis, and the cost so far (work-organizer.md). The parts read as steps on a rail:
	// one marker per part, a strip of the whole split's progress above them, and the merged token
	// budget and time in one row below. The OpenCodeReview pass is a part like the others (D134),
	// so the panel shows one only where the review has one and never says it otherwise.
	let {
		item,
		requestId,
		onAgain,
		busy = false
	}: { item: ReviewSplit; requestId: string; onAgain: () => void; busy?: boolean } = $props();
	const qc = useQueryClient();
	const parts = $derived(item.parts);
	const qaParts = $derived(parts.filter((t) => t.kind === 'part'));
	const hasOCR = $derived(parts.some((t) => t.kind === 'ocr'));
	const done = $derived(parts.filter((t) => t.status === 'done').length);
	const failed = $derived(parts.filter((t) => t.status === 'failed').length);
	let cancelling = $state(false);

	const n = (v: number) => v.toLocaleString('en');
	const pct = $derived(
		item.tokenBudget ? Math.min(100, (item.tokensUsed / item.tokenBudget) * 100) : 0
	);

	async function cancel() {
		cancelling = true;
		try {
			await unwrap(
				api.POST('/api/review-splits/{id}/cancel', { params: { path: { id: item.id } } })
			);
			void qc.invalidateQueries({ queryKey: ['review-request', requestId] });
			toast.success('Review in parts cancelled.');
		} catch (err) {
			toast.error(err instanceof Error ? err.message : String(err));
		} finally {
			cancelling = false;
		}
	}

	function stepState(t: ReviewPart): { label: string; class: string; spin?: boolean } {
		switch (t.status) {
			case 'pending':
				return { label: 'Waiting', class: 'text-muted-foreground' };
			case 'running':
				return {
					label: t.runStatus === 'queued' ? 'Queued' : 'Running',
					class: 'text-primary',
					spin: true
				};
			case 'done':
				return { label: 'Done', class: '' };
			default:
				return {
					label: t.kind === 'part' ? 'Not reviewed' : 'Failed',
					class: 'border-destructive text-destructive'
				};
		}
	}

	const caseLabel: Record<string, string> = {
		running: 'Running',
		done: 'Done',
		failed: 'Failed',
		cancelled: 'Cancelled'
	};

	// What a part is called and what it is about, for its row, the strip and the rail's labels.
	const name = (t: ReviewPart) =>
		t.kind === 'part'
			? `Part ${parts.indexOf(t) + 1}`
			: t.kind === 'synthesis'
				? 'Synthesis'
				: 'OpenCodeReview pass';
	const about = (t: ReviewPart) =>
		t.kind === 'part'
			? t.title
			: t.kind === 'synthesis'
				? 'merge and cross-part check'
				: 'the whole change';
	const marker = (t: ReviewPart) =>
		t.status === 'pending'
			? 'border-2 border-dashed border-input bg-transparent'
			: t.status === 'failed'
				? 'bg-destructive'
				: t.kind === 'part'
					? 'bg-agent-qa'
					: t.kind === 'ocr'
						? 'bg-primary'
						: 'bg-muted-foreground/60';
	const seg = (t: ReviewPart) =>
		t.status === 'done'
			? 'bg-success'
			: t.status === 'failed'
				? 'bg-destructive'
				: t.status === 'running'
					? 'bg-primary animate-pulse'
					: 'bg-border';
	const wide = (i: number) => (i === 0 ? 'flex-[1.6]' : 'flex-1');
	// What the split is: one sentence, so it reads with a capital and a full stop and never
	// mentions the OpenCodeReview pass unless the review has one (D134).
	const how = $derived(
		`${n(item.plan.files.length)} ${item.plan.files.length === 1 ? 'file' : 'files'}, about ${n(item.plan.tokens)} tokens of diff. QA reviews ${item.parallel >= qaParts.length ? 'them side by side' : `${item.parallel} parts at a time`}${hasOCR ? ', the OpenCodeReview pass reviews the whole change beside it' : ''}, and the synthesis merges them into one review.`
	);
	const progressWords = $derived(
		`${done} of ${parts.length} done${failed ? ` · ${failed} failed` : ''}`
	);
	const took = $derived(
		`${item.status === 'running' ? 'So far' : 'Took'} ${formatDuration(item.createdAt, item.finishedAt)}`
	);
</script>

<section class="flex flex-col gap-4 text-sm">
	<div class="flex flex-wrap items-start justify-between gap-3">
		<div class="flex min-w-0 flex-col gap-1">
			<h2 class="text-lg leading-7 font-bold">Review in parts</h2>
			<p class="max-w-[46rem] leading-6 text-muted-foreground">{how}</p>
		</div>
		<div class="flex shrink-0 items-center gap-2">
			<span class="whitespace-nowrap text-muted-foreground">{progressWords}</span>
			{#if item.status === 'running'}
				<Button size="sm" variant="outline" disabled={cancelling} onclick={cancel}>Cancel</Button>
			{:else}
				{#if item.status === 'failed' || item.status === 'cancelled'}
					<Badge variant={item.status === 'failed' ? 'destructive' : 'outline'} class="h-7">
						{caseLabel[item.status]}
					</Badge>
				{/if}
				<Button size="sm" variant="outline" disabled={busy} onclick={onAgain}>Review again</Button>
			{/if}
		</div>
	</div>

	{#if item.error}
		<p class="leading-6 [overflow-wrap:anywhere] text-destructive">{item.error}</p>
	{/if}

	{#if parts.length}
		<!-- The whole split at a glance: one segment per part, running / done / failed / waiting. -->
		<div
			class="flex gap-1"
			role="img"
			aria-label={`Progress: ${parts.map((t) => `${name(t)} ${stepState(t).label.toLowerCase()}`).join(', ')}`}
		>
			{#each parts as t, i (t.id)}
				<span class={cn('h-1.5 rounded-full', wide(i), seg(t))}></span>
			{/each}
		</div>
		<div class="flex gap-1 text-[11px] leading-4 text-muted-foreground" aria-hidden="true">
			{#each parts as t, i (t.id)}
				<span class={cn('min-w-0 truncate', wide(i))}>{name(t)}</span>
			{/each}
		</div>
	{/if}

	{#if parts.length}
		<ol class="flex flex-col">
			{#each parts as t, i (t.id)}
				{@const s = stepState(t)}
				{@const last = i === parts.length - 1}
				<li class="grid grid-cols-[1.75rem_minmax(0,1fr)] gap-x-3.5">
					<div class="flex flex-col items-center gap-1">
						<span
							class={cn(
								'mt-0.5 grid size-4 shrink-0 place-items-center rounded-md text-white',
								marker(t),
								t.status === 'running' && 'live-dot'
							)}
							title={name(t)}
						>
							{#if t.status === 'done'}
								<Check class="size-2.5" strokeWidth={3} />
							{:else if t.status === 'failed'}
								<X class="size-2.5" strokeWidth={3} />
							{/if}
						</span>
						{#if !last}<span class="w-0.5 flex-1 bg-border" aria-hidden="true"></span>{/if}
					</div>
					<div
						class={cn(
							'flex min-w-0 flex-col gap-1.5',
							i > 0 && 'border-t border-border/60 pt-3',
							!last && 'pb-3'
						)}
					>
						<div class="flex flex-wrap items-center gap-x-2 gap-y-0.5">
							<span class="min-w-0 text-sm leading-5 font-medium">{name(t)}</span>
							<span class="text-sm text-muted-foreground">{about(t)}</span>
							<span class="ml-auto flex shrink-0 items-center gap-2">
								{#if t.attempts > 1}
									<span class="text-xs text-muted-foreground">attempt {t.attempts}</span>
								{/if}
								{#if t.runId}
									<a
										href={resolve('/(app)/guild/runs/[id]', { id: t.runId })}
										class="text-xs text-muted-foreground underline-offset-2 hover:text-foreground hover:underline"
									>
										Run
									</a>
								{/if}
								<Badge variant="outline" class={cn('h-6 gap-1', s.class)}>
									{#if s.spin}<LoaderCircle class="size-3 animate-spin" />{/if}
									{s.label}
								</Badge>
							</span>
						</div>
						{#if t.kind === 'part' || t.runTokens}
							<div class="flex flex-wrap gap-x-4 gap-y-0.5 text-xs text-muted-foreground">
								{#if t.kind === 'part'}
									<span>{t.files.length} {t.files.length === 1 ? 'file' : 'files'}</span>
									<span>about {n(t.tokens)} tokens of diff</span>
								{/if}
								{#if t.runTokens}
									<span>
										{n(t.runTokens)} tokens used{t.status === 'running' ? ' so far' : ''}
									</span>
								{/if}
							</div>
						{/if}
						{#if t.error && t.status === 'failed'}
							<p class="text-xs text-destructive">{t.error}</p>
						{/if}
						{#if t.kind === 'synthesis' && t.status === 'pending' && !t.error}
							<p class="text-xs leading-5 text-muted-foreground">
								Starts when the parts have finished; it merges their reviews and checks how they fit
								together.
							</p>
						{/if}
						{#if t.result}
							<div class="flex flex-col gap-1">
								<span class="flex items-center gap-2">
									<Verdict verdict={t.result.verdict} />
									<span class="text-xs text-muted-foreground">
										{t.result.comments?.length ?? 0} comments
									</span>
								</span>
								<p class="leading-relaxed">{t.result.summary}</p>
							</div>
						{/if}
						{#if t.kind === 'part' && t.files.length}
							<details class="text-xs">
								<summary class="cursor-pointer text-muted-foreground hover:text-foreground">
									Files
								</summary>
								<ul class="mt-1 flex flex-col gap-0.5 font-mono">
									{#each t.files as f (f)}<li class="break-all">{f}</li>{/each}
								</ul>
							</details>
						{/if}
					</div>
				</li>
			{/each}
		</ol>
	{/if}

	<div
		class="flex flex-wrap items-center gap-x-6 gap-y-1.5 border-t border-border/60 pt-3 text-xs text-muted-foreground"
	>
		<span class="flex min-w-0 flex-[1_1_20rem] items-center gap-2">
			<span class="tabular-nums">
				{n(item.tokensUsed)} of {n(item.tokenBudget)} tokens
			</span>
			<span
				class="h-1.5 min-w-6 flex-1 overflow-hidden rounded-full bg-muted"
				role="img"
				aria-label={`${pct}% of the token budget`}
			>
				<span
					class="block h-full min-w-[2px] rounded-full bg-primary"
					style="width: {Math.max(pct, 0.5)}%"
				></span>
			</span>
		</span>
		<span class="flex items-center gap-1.5 whitespace-nowrap tabular-nums">{took}</span>
		{#if item.plan.skipped.length}
			<span class="font-mono text-xs">Skipped: {item.plan.skipped.join(', ')}</span>
		{/if}
	</div>
</section>
