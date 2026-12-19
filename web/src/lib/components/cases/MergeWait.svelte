<script lang="ts">
	import { useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';
	import HintButton from '#lib/components/HintButton.svelte';
	import { invalidate } from '#lib/invalidate.js';
	import { api, unwrap } from '#lib/api/client.js';

	// A task whose change was pushed as a branch, without a pull request, waits for someone to
	// merge the branch (D111). Zunft recognises the merge after a fetch of the repository, also a
	// squash or a rebase, by the changes being there. Where it can't, a person says it is merged.
	// One row per repository: what was pushed, into what, and the press for "I merged it myself".
	// The explanation of what a wait means is the stage's note now, said once; this row is the
	// fact and the decision.
	let {
		taskId,
		title = '',
		repo,
		branch,
		into
	}: { taskId: string; title?: string; repo: string; branch: string; into: string } = $props();

	const qc = useQueryClient();
	let busy = $state(false);

	async function merged() {
		busy = true;
		try {
			await unwrap(api.POST('/api/work-items/{id}/merged', { params: { path: { id: taskId } } }));
			invalidate(qc, ['case', 'cases', 'work-item', 'work-items']);
			toast.success(`Noted: it is on ${into}.`);
		} catch (err) {
			toast.error(err instanceof Error ? err.message : String(err));
		} finally {
			busy = false;
		}
	}
</script>

<div
	class="flex flex-wrap items-center gap-x-3 gap-y-1.5 border-t border-border/60 py-2.5 text-[13px] leading-5 first:border-t-0"
>
	<span
		class="max-w-[16rem] min-w-0 truncate rounded-md bg-muted px-1.5 py-0.5 font-mono text-xs"
		title={repo}
	>
		{repo}
	</span>
	{#if title}
		<span class="min-w-0 truncate font-medium">{title}</span>
	{/if}
	<span class="min-w-0 truncate font-mono text-xs text-muted-foreground" title={branch}>
		{branch}
	</span>
	<span class="text-xs text-muted-foreground">into {into}</span>
	<span class="flex-1"></span>
	<HintButton
		size="sm"
		variant="outline"
		disabled={busy}
		hint="For a merge Zunft doesn’t recognise. It sees merge commits, squashes and rebases; not when the same lines changed again on {into} since, or the branch was gone before it fetched it."
		onclick={merged}
	>
		It’s merged
	</HintButton>
</div>
