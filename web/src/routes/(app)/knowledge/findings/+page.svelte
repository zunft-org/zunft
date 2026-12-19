<script lang="ts">
	import { tick } from 'svelte';
	import { createQuery } from '@tanstack/svelte-query';
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import type { ResolvedPathname } from '$app/types';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import { Skeleton } from '#lib/components/ui/skeleton/index.js';
	import Flag from '@lucide/svelte/icons/flag';
	import Segmented from '#lib/components/Segmented.svelte';
	import SplitView from '#lib/components/SplitView.svelte';
	import FindingDetail from '#lib/components/FindingDetail.svelte';
	import type { Finding } from '#lib/api/client.js';
	import { findingStanding } from '#lib/findings.js';
	import { findingStatsQuery, findingsQuery } from '#lib/queries.js';
	import { reveal, rowClass } from '#lib/split.js';
	import { severityOf } from '#lib/present.js';
	import { formatDateTime, shortAge } from '#lib/format.js';
	import { cn } from '#lib/utils.js';

	// The record of what the Auditor found (D81, D106): every finding, open or decided, with its
	// file and line, to search and to filter by repository and severity, and how each kind of
	// finding fared. New findings are taken on in Work; this page is where one looks a finding up.
	const all = createQuery(() => findingsQuery());
	const newInWork = `${resolve('/(app)/work')}?tab=findings` as ResolvedPathname;
	const stats = createQuery(() => findingStatsQuery());

	type Tab = 'open' | 'dismissed' | 'resolved' | 'kinds';
	// The tab and the selection live in the address, so Back and a reload return to them (the
	// pattern of Work, Chat and Runs): ?tab=… names the queue, ?id= the finding.
	const isTab = (t: string | null): t is Tab =>
		t === 'open' || t === 'dismissed' || t === 'resolved' || t === 'kinds';
	const tab = $derived<Tab>(
		isTab(page.url.searchParams.get('tab')) ? (page.url.searchParams.get('tab') as Tab) : 'open'
	);
	let search = $state('');
	let repo = $state('');
	let severity = $state('');

	function to(changes: Record<string, string | null>) {
		const q = new URLSearchParams(page.url.search);
		for (const [k, v] of Object.entries(changes)) {
			if (v === null) q.delete(k);
			else q.set(k, v);
		}
		const qs = q.toString();
		void goto(`${resolve('/(app)/knowledge/findings')}${qs ? `?${qs}` : ''}` as ResolvedPathname, {
			replace: true,
			reset: false
		});
	}

	const byStatus = $derived({
		open: (all.data ?? []).filter((f) => f.status === 'new' || f.status === 'acknowledged'),
		dismissed: (all.data ?? []).filter((f) => f.status === 'dismissed'),
		resolved: (all.data ?? []).filter((f) => f.status === 'resolved')
	});
	const repos = $derived(
		[...new Set((all.data ?? []).map((f) => f.repo).filter(Boolean))].sort((a, b) =>
			a.localeCompare(b)
		)
	);
	// The kind of finding: the Auditor's category, or the rule of a finding from before (D81).
	const category = (detector: string) => detector.replace(/^auditor:/, '');
	const rank = { high: 0, medium: 1, low: 2 } as const;
	const items = $derived.by(() => {
		if (tab === 'kinds') return [];
		const q = search.trim().toLowerCase();
		return byStatus[tab]
			.filter(
				(f) =>
					(!repo || f.repo === repo) &&
					(!severity || f.severity === severity) &&
					(!q ||
						[f.title, f.repo, f.explanation, f.domain, category(f.detector)].some((v) =>
							v.toLowerCase().includes(q)
						))
			)
			.sort((a, b) => rank[a.severity] - rank[b.severity] || b.lastSeen.localeCompare(a.lastSeen));
	});
	const filtered = $derived(!!search.trim() || !!repo || !!severity);

	const selectedId = $derived(page.url.searchParams.get('id'));
	const selected = $derived(items.find((f) => f.id === selectedId) ?? items[0] ?? null);
	let listEl = $state<HTMLElement>();
	let detailEl = $state<HTMLElement>();

	// A finding named in the address opens selected and in view, once its tab's list is here.
	let placed = false;
	$effect(() => {
		if (placed || !selected) return;
		placed = true;
		void tick().then(() =>
			listEl
				?.querySelector(`[data-item="${CSS.escape(selected.id)}"]`)
				?.scrollIntoView({ block: 'center' })
		);
	});

	// A link that names a finding without a tab picks the tab its status lives in (a dismissed
	// finding isn't in Closed… it is in Dismissed), once the findings are here.
	$effect(() => {
		if (page.url.searchParams.get('tab') || !selectedId || !all.data) return;
		const f = all.data.find((x) => x.id === selectedId);
		if (!f) return;
		const statusTab: Tab =
			f.status === 'dismissed' ? 'dismissed' : f.status === 'resolved' ? 'resolved' : 'open';
		if (statusTab !== 'open') to({ tab: statusTab, id: selectedId });
	});

	function select(f: Finding) {
		void to({ tab, id: f.id });
		void tick().then(() => reveal(detailEl));
	}
	function onkeydown(e: KeyboardEvent) {
		if (e.metaKey || e.ctrlKey || e.altKey) return;
		const t = e.target as HTMLElement;
		if (t.closest('input, textarea, select, [contenteditable], [role="dialog"]')) return;
		// o opens the finding's case (via its task), like Work's queue opens a decision's case.
		if (e.key === 'o') {
			const task = selected?.task;
			if (task) {
				e.preventDefault();
				void goto(resolve('/(app)/work/tasks/[id]', { id: task.id }));
			}
			return;
		}
		const step = ['j', 'ArrowDown'].includes(e.key) ? 1 : ['k', 'ArrowUp'].includes(e.key) ? -1 : 0;
		const next = step && selected ? items[items.indexOf(selected) + step] : null;
		if (!next) return;
		e.preventDefault();
		select(next);
		void tick().then(() =>
			listEl
				?.querySelector(`[data-item="${CSS.escape(next.id)}"]`)
				?.scrollIntoView({ block: 'nearest' })
		);
	}

	const sevText = (s?: string | null) => severityOf(s).text;
	const sevDot = (s?: string | null) => severityOf(s).dot;
	const field =
		'h-8 rounded-lg border border-input bg-background px-2.5 text-[13px] outline-none focus-visible:ring-2 focus-visible:ring-ring/50';
</script>

<svelte:head><title>Findings · Zunft</title></svelte:head>
<svelte:window {onkeydown} />

<div class="fill-window">
	<div class="flex shrink-0 flex-wrap items-center gap-x-4 gap-y-2 border-b px-(--gx) py-2.5">
		<h1 class="text-xl leading-8 font-bold">Findings</h1>
		<Segmented
			label="Show"
			value={tab}
			onchange={(t) => to({ tab: t })}
			items={[
				{ id: 'open', label: 'Open', count: byStatus.open.length },
				{ id: 'dismissed', label: 'Dismissed', count: byStatus.dismissed.length },
				{ id: 'resolved', label: 'Resolved', count: byStatus.resolved.length },
				{ id: 'kinds', label: 'By kind' }
			]}
		/>
		<span class="flex-1"></span>
		{#if tab !== 'kinds'}
			<input
				type="search"
				bind:value={search}
				placeholder="Search the findings"
				aria-label="Search the findings"
				class={cn(field, 'w-56 max-w-full')}
			/>
			<select bind:value={repo} aria-label="Repository" class={cn(field, 'max-w-56')}>
				<option value="">Every repository</option>
				{#each repos as r (r)}<option value={r}>{r}</option>{/each}
			</select>
			<select bind:value={severity} aria-label="Severity" class={field}>
				<option value="">Any severity</option>
				<option value="high">High</option>
				<option value="medium">Medium</option>
				<option value="low">Low</option>
			</select>
		{/if}
	</div>

	{#if all.isPending}
		<div
			class="flex flex-col gap-3 px-(--gx) py-5"
			aria-busy="true"
			aria-label="Loading the findings"
		>
			{#each { length: 6 }, i (i)}
				<Skeleton class="h-11 w-full max-w-3xl rounded-lg" />
			{/each}
		</div>
	{:else if (all.data ?? []).length === 0}
		<div class="grid flex-1 place-items-center p-8">
			<Empty.Root>
				<Empty.Header>
					<Empty.Media variant="icon"><Flag /></Empty.Media>
					<Empty.Title>No findings</Empty.Title>
					<Empty.Description>
						The Auditor reads each repository once its default branch has moved, at most once a
						week, or when someone starts an audit on the repository's page.
					</Empty.Description>
				</Empty.Header>
			</Empty.Root>
		</div>
	{:else if tab === 'kinds'}
		<div class="min-h-0 flex-1 overflow-y-auto px-(--gx) py-5">
			<p class="mb-3 max-w-3xl text-[13px] leading-5 text-muted-foreground">
				How each kind of finding fared: many dismissed ones say the Auditor reports something the
				team doesn't want to hear about.
			</p>
			<div class="max-w-3xl overflow-x-auto">
				<table class="w-full border-separate border-spacing-0 text-[13px] leading-[18px]">
					<thead>
						<tr
							class="text-left text-[11px] leading-[14px] font-semibold tracking-[0.06em] text-muted-foreground uppercase"
						>
							<th scope="col" class="border-b py-1.5 pr-3">Kind</th>
							<th scope="col" class="border-b py-1.5 pr-3 text-right">Open</th>
							<th scope="col" class="border-b py-1.5 pr-3 text-right">Resolved</th>
							<th scope="col" class="border-b py-1.5 text-right">Dismissed</th>
						</tr>
					</thead>
					<tbody>
						{#each stats.data ?? [] as s (s.detector)}
							<tr>
								<th scope="row" class="border-b border-border/60 py-2 pr-3 text-left font-medium">
									{category(s.detector)}
								</th>
								<td class="border-b border-border/60 py-2 pr-3 text-right tabular-nums">
									{s.open}
								</td>
								<td class="border-b border-border/60 py-2 pr-3 text-right tabular-nums">
									{s.resolved}
								</td>
								<td class="border-b border-border/60 py-2 text-right tabular-nums">
									{s.dismissed}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		</div>
	{:else}
		<SplitView
			label="Findings"
			bind:listElement={listEl}
			bind:detailElement={detailEl}
			listWidth="34rem"
		>
			{#snippet list()}
				<p class="border-b border-border/60 px-(--gx) py-2 text-xs leading-5 text-muted-foreground">
					{items.length}
					{items.length === 1 ? 'finding' : 'findings'}{filtered ? ' match' : ''}. New ones are
					taken on in
					<a href={newInWork} class="font-medium text-primary hover:underline"> Work </a>.
				</p>
				{#each items as f (f.id)}
					<button
						type="button"
						data-item={f.id}
						class={rowClass(selected?.id === f.id)}
						aria-current={selected?.id === f.id}
						onclick={() => select(f)}
					>
						<span class="flex items-center gap-3">
							<span class="flex min-w-0 flex-1 flex-col">
								<span class="truncate text-sm leading-5 font-medium">{f.title}</span>
								<span class="truncate text-xs leading-4 text-muted-foreground">
									{f.repo || f.services.join(', ')} · {category(f.detector)} · {findingStanding(f)}
								</span>
							</span>
							<span
								class={cn(
									'inline-flex w-[4.75rem] shrink-0 items-center gap-1.5 text-[13px] font-semibold capitalize',
									sevText(f.severity)
								)}
							>
								<span class={cn('size-2 rounded-full', sevDot(f.severity))} aria-hidden="true"
								></span>
								{f.severity}
							</span>
							<time
								datetime={f.lastSeen}
								title={`Last seen ${formatDateTime(f.lastSeen)}`}
								class="w-8 shrink-0 text-right text-[13px] text-muted-foreground tabular-nums"
							>
								{shortAge(f.lastSeen)}
							</time>
						</span>
					</button>
				{:else}
					<p class="px-(--gx) py-4 text-sm text-muted-foreground">
						{filtered ? 'No finding matches.' : 'Nothing here.'}
					</p>
				{/each}
			{/snippet}
			{#snippet detail()}
				{#if selected}
					{#key selected.id}
						<div class="flex flex-1 animate-in flex-col duration-200 fade-in">
							<FindingDetail finding={selected} />
						</div>
					{/key}
				{/if}
			{/snippet}
		</SplitView>
	{/if}
</div>
