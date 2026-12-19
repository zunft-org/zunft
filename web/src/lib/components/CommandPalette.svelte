<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import Search from '@lucide/svelte/icons/search';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { casesQuery, reposQuery, runsQuery } from '#lib/queries.js';
	import { runTitle } from '#lib/runs.js';
	import { agentOf } from '#lib/agents.js';
	import { cn } from '#lib/utils.js';

	// The command palette (D82): ⌘K jumps to a page, repository, case or run. Pages come first,
	// then the repositories, cases and runs that are named; the list narrows as one types.
	let open = $state(false);

	function pages(q: string) {
		const t = q.trim().toLowerCase();
		const all = [
			{ label: 'Work', to: resolve('/(app)/work') },
			{ label: 'Chat', to: resolve('/(app)/chat') },
			{ label: 'Knowledge — the map', to: resolve('/(app)/knowledge') },
			{ label: 'Repositories', to: resolve('/(app)/knowledge/repos') },
			{ label: 'Findings', to: resolve('/(app)/knowledge/findings') },
			{ label: 'Runs', to: resolve('/(app)/guild/runs') },
			{ label: 'Model capacity', to: resolve('/(app)/guild/capacity') },
			{ label: 'Memory', to: resolve('/(app)/knowledge/memory') }
		];
		return all.filter((p) => !t || p.label.toLowerCase().includes(t));
	}

	const repos = createQuery(() => reposQuery());
	const cases = createQuery(() => casesQuery());
	const runs = createQuery(() => runsQuery());

	let q = $state('');
	const hit = $derived.by(() => {
		const t = q.trim().toLowerCase();
		const match = (...words: (string | undefined)[]) =>
			!t || words.some((w) => (w ?? '').toLowerCase().includes(t));
		return {
			repos: (repos.data ?? []).filter((r) => match(r.name)).slice(0, 5),
			cases: (cases.data ?? []).filter((c) => match(c.title, ...(c.repos ?? []))).slice(0, 5),
			runs: (runs.data ?? []).filter((r) => match(runTitle(r), r.task, r.repo)).slice(0, 5)
		};
	});

	function onkeydown(e: KeyboardEvent) {
		if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
			e.preventDefault();
			open = !open;
			if (open) q = '';
		}
		if (e.key === 'Escape') open = false;
	}

	const row =
		'flex w-full items-center gap-3 rounded-lg px-3 py-2 text-left text-sm hover:bg-muted';
	const kind = 'text-xs font-semibold tracking-[0.06em] text-muted-foreground uppercase';
</script>

<svelte:window {onkeydown} />

<Dialog.Root bind:open>
	<Dialog.Content class="gap-0 overflow-hidden p-0 sm:max-w-lg">
		<div class="border-b px-4 py-3">
			<Label for="palette-q" class="sr-only">Jump to a page, repository, case or run</Label>
			<div class="relative">
				<Search
					class="pointer-events-none absolute top-1/2 left-2 size-4 -translate-y-1/2 text-muted-foreground"
					aria-hidden="true"
				/>
				<Input
					id="palette-q"
					bind:value={q}
					placeholder="Work, a repository, a case or a run…"
					class="border-0 bg-transparent pl-8 shadow-none focus-visible:ring-0"
				/>
			</div>
		</div>
		<div class="max-h-[60vh] overflow-y-auto px-2 py-2">
			{#if pages(q).length}
				<p class={cn(kind, 'px-3 pt-1 pb-1.5')}>Pages</p>
				{#each pages(q) as p (p.to)}
					<button
						type="button"
						class={row}
						onclick={() => {
							open = false;
							void goto(p.to);
						}}
					>
						{p.label}
					</button>
				{/each}
			{/if}
			{#if hit.repos.length}
				<p class={cn(kind, 'px-3 pt-2 pb-1.5')}>Repositories</p>
				{#each hit.repos as r (r.id)}
					<button
						type="button"
						class={row}
						onclick={() => {
							open = false;
							void goto(resolve('/(app)/knowledge/repos/[id]', { id: r.id }));
						}}
					>
						<span class="min-w-0 flex-1 truncate font-mono">{r.name}</span>
					</button>
				{/each}
			{/if}
			{#if hit.cases.length}
				<p class={cn(kind, 'px-3 pt-2 pb-1.5')}>Cases</p>
				{#each hit.cases as c (c.id)}
					<button
						type="button"
						class={row}
						onclick={() => {
							open = false;
							void goto(resolve('/(app)/work/cases/[id]', { id: c.id }));
						}}
					>
						<span class="min-w-0 flex-1 truncate">{c.title}</span>
						<span class="shrink-0 text-xs text-muted-foreground">
							{c.repos.slice(0, 2).join(', ')}
						</span>
					</button>
				{/each}
			{/if}
			{#if hit.runs.length}
				<p class={cn(kind, 'px-3 pt-2 pb-1.5')}>Runs</p>
				{#each hit.runs as r (r.id)}
					<button
						type="button"
						class={row}
						onclick={() => {
							open = false;
							void goto(resolve('/(app)/guild/runs/[id]', { id: r.id }));
						}}
					>
						<span class="min-w-0 flex-[3] truncate">{runTitle(r)}</span>
						<span class="min-w-0 flex-1 truncate text-xs text-muted-foreground">
							{agentOf(r.role).name} · {r.repo}
						</span>
					</button>
				{/each}
			{/if}
			{#if !pages(q).length && !hit.repos.length && !hit.cases.length && !hit.runs.length}
				<p class="px-3 py-6 text-center text-sm text-muted-foreground">Nothing matches.</p>
			{/if}
		</div>
	</Dialog.Content>
</Dialog.Root>
