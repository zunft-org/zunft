<script lang="ts">
	import { useQueryClient } from '@tanstack/svelte-query';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import type { Decision } from '#lib/api/client.js';
	import { act, decisionsApi, scopeLabel, sourceLinks } from '#lib/memory.js';
	import { timeAgo } from '#lib/format.js';

	// One row of Memory › Automation: what the machine decided, its evidence, and a way back.
	let { decision }: { decision: Decision } = $props();

	const qc = useQueryClient();
	const entry = $derived(decision.entry);
	const links = $derived(entry ? sourceLinks(entry) : []);
	const undoable = $derived(
		!decision.undone && (decision.kind === 'confirmed' || decision.kind === 'retired')
	);
	const label = $derived(
		{
			confirmed: 'Auto-confirmed',
			retired: 'Auto-retired',
			renewed: 'Renewed',
			restored: 'Restored',
			correction: 'Corrected'
		}[decision.kind] ?? decision.kind
	);
</script>

<article class="flex flex-col gap-3">
	<div class="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
		<Badge variant={decision.kind === 'retired' ? 'secondary' : 'default'}>{label}</Badge>
		{#if entry}
			<Badge variant="secondary">{scopeLabel(entry)}</Badge>
		{/if}
		<span>by {decision.byName} · {timeAgo(decision.createdAt)}</span>
		{#if decision.undone}
			<span class="text-muted-foreground">· undone</span>
		{/if}
	</div>
	<p class="leading-relaxed">{entry?.content ?? decision.summary}</p>
	{#if links.length}
		<p class="flex flex-wrap gap-x-3 text-sm text-muted-foreground">
			Evidence:
			{#each links as l (l.href)}
				<a href={l.href} target="_blank" rel="external noopener noreferrer" class="underline">
					{l.label}
				</a>
			{/each}
		</p>
	{:else if decision.evidence}
		<p class="text-sm text-muted-foreground">Evidence: {decision.evidence}</p>
	{/if}
	{#if decision.undone}
		<p class="text-sm text-muted-foreground">Undone {timeAgo(decision.undoneAt ?? '')}.</p>
	{:else if undoable}
		<div>
			<Button
				size="sm"
				variant="outline"
				onclick={() =>
					act(
						qc,
						() => decisionsApi.undo(decision.id),
						decision.kind === 'confirmed' ? 'Back to review.' : 'Restored.'
					)}
			>
				{decision.kind === 'confirmed' ? 'Send back to review' : 'Restore'}
			</Button>
		</div>
	{/if}
</article>
