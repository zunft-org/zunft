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
	// then the repositories, cases and runs that are named; the list narrows as one types, and
	// ↑/↓ walk it with ↵ opening (the search box is focused when the palette opens).
	let open = $state(false);
	let cursor = $state(0);

	function focusSearch() {
		// The palette's own input: the dialog would focus its content otherwise.
		document.getElementById('palette-q')?.focus();
	}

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

	type Row = {
		group: string;
		label: string;
		sub?: string;
		go: () => void;
	};
	/** The rows in order, with the palette's cursor over them, grouped for the headers. */
	const rows = $derived.by<Row[]>(() => {
		const out: Row[] = [];
		for (const p of pages(q))
			out.push({
				group: 'Pages',
				label: p.label,
				go: () => {
					open = false;
					void goto(p.to);
				}
			});
		for (const r of hit.repos)
			out.push({
				group: 'Repositories',
				label: r.name,
				go: () => {
					open = false;
					void goto(resolve('/(app)/knowledge/repos/[id]', { id: r.id }));
				}
			});
		for (const c of hit.cases)
			out.push({
				group: 'Cases',
				label: c.title,
				sub: c.repos.slice(0, 2).join(', '),
				go: () => {
					open = false;
					void goto(resolve('/(app)/work/cases/[id]', { id: c.id }));
				}
			});
		for (const r of hit.runs)
			out.push({
				group: 'Runs',
				label: runTitle(r),
				sub: `${agentOf(r.role).name} · ${r.repo}`,
				go: () => {
					open = false;
					void goto(resolve('/(app)/guild/runs/[id]', { id: r.id }));
				}
			});
		return out;
	});
	$effect(() => {
		void q;
		void open;
		cursor = 0;
	});

	function pick(i: number) {
		const r = rows[i];
		if (r) r.go();
	}
	function onInputKeydown(e: KeyboardEvent) {
		if (e.key === 'ArrowDown') {
			e.preventDefault();
			cursor = Math.min(rows.length - 1, cursor + 1);
		} else if (e.key === 'ArrowUp') {
			e.preventDefault();
			cursor = Math.max(0, cursor - 1);
		} else if (e.key === 'Enter') {
			e.preventDefault();
			pick(cursor);
		}
	}

	function onkeydown(e: KeyboardEvent) {
		if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
			e.preventDefault();
			open = !open;
			q = '';
		}
		if (e.key === 'Escape') open = false;
	}

	const row =
		'flex w-full items-center gap-3 rounded-lg px-3 py-2 text-left text-sm hover:bg-muted';
	const kind = 'text-xs font-semibold tracking-[0.06em] text-muted-foreground uppercase';
	// The rows grouped by their header, in order, with each row's cursor.
	const groups = $derived.by(() => {
		const out: { group: string; rows: Row[] }[] = [];
		for (let i = 0; i < rows.length; i++) {
			const r = rows[i];
			let g = out.find((x) => x.group === r.group);
			if (!g) out.push((g = { group: r.group, rows: [] }));
			g.rows.push(r);
		}
		return out;
	});
	const indexOf = (r: Row) => rows.indexOf(r);
</script>

<svelte:window {onkeydown} />

<Dialog.Root bind:open>
	<Dialog.Content
		class="gap-0 overflow-hidden p-0 sm:max-w-lg"
		onOpenAutoFocus={(e) => {
			e.preventDefault();
			focusSearch();
		}}
	>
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
					onkeydown={onInputKeydown}
				/>
			</div>
		</div>
		<div class="max-h-[60vh] overflow-y-auto px-2 py-2">
			{#each groups as g (g.group)}
				<p class={cn(kind, 'px-3 pt-1 pb-1.5')}>{g.group}</p>
				{#each g.rows as r (indexOf(r))}
					<button
						type="button"
						class={cn(row, indexOf(r) === cursor && 'bg-secondary')}
						aria-current={indexOf(r) === cursor ? true : undefined}
						onclick={() => pick(indexOf(r))}
						onmouseenter={() => (cursor = indexOf(r))}
					>
						<span class="min-w-0 flex-1 truncate">{r.label}</span>
						{#if r.sub}
							<span class="min-w-0 flex-1 truncate text-xs text-muted-foreground">{r.sub}</span>
						{/if}
					</button>
				{/each}
			{:else}
				<p class="px-3 py-6 text-center text-sm text-muted-foreground">Nothing matches.</p>
			{/each}
		</div>
		<div class="flex items-center gap-4 border-t px-4 py-2 text-[11.5px] text-muted-foreground">
			<span><kbd class="kbd">↑</kbd><kbd class="kbd">↓</kbd> move</span>
			<span><kbd class="kbd">↵</kbd> open</span>
			<span><kbd class="kbd">esc</kbd> close</span>
			<span class="flex-1"></span>
			<span>filtered to what you can see</span>
		</div>
	</Dialog.Content>
</Dialog.Root>
