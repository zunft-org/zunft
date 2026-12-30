<script lang="ts">
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';
	import { Button } from '#lib/components/ui/button/index.js';
	import { invalidate } from '#lib/invalidate.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import DecisionBar from '#lib/components/DecisionBar.svelte';
	import HintButton from '#lib/components/HintButton.svelte';
	import Ago from '#lib/components/Ago.svelte';
	import Prose from '#lib/components/Prose.svelte';
	import Section from '#lib/components/Section.svelte';
	import { api, unwrap } from '#lib/api/client.js';
	import { gateDecided } from '#lib/decided.js';
	import { caseQuery } from '#lib/queries.js';
	import { agentOf, isAgentRole } from '#lib/agents.js';

	// A run of the case proposes about the case: to stop it (its agent found the work already
	// done or superseded), or to change its plan (a revision, D148: the work found a repository
	// the plan the case is carrying out doesn't cover). Only a person decides. Accepting a stop
	// closes the case with the agent's reason, under the person's name; accepting a rescope asks
	// the Architect for a revised plan; rejecting keeps the case going, and the note is told to
	// the case's next run so it doesn't ask again.
	let {
		caseId,
		gateId
	}: {
		caseId: string;
		gateId: string;
	} = $props();

	const qc = useQueryClient();
	const query = createQuery(() => caseQuery(caseId));
	const c = $derived(query.data);
	const proposal = $derived(c?.proposals.find((p) => p.id === gateId));
	const rescope = $derived(proposal?.action === 'rescope');
	const who = $derived(
		proposal && isAgentRole(proposal.role) ? agentOf(proposal.role).name : proposal?.role
	);
	let closing = $state(false);
	let keeping = $state(false);
	let keepNote = $state('');
	let busy = $state(false);

	async function act(fn: () => Promise<unknown>, done: string) {
		busy = true;
		try {
			await fn();
			invalidate(qc, [['case', caseId], ['cases'], ['work-items'], ['runs'], ['findings']]);
			if (proposal) gateDecided(qc, proposal.id);
			toast.success(done);
		} catch (err) {
			toast.error(err instanceof Error ? err.message : String(err));
		} finally {
			busy = false;
		}
	}
	const accept = (done: string) =>
		act(
			() =>
				unwrap(api.POST('/api/case-proposals/{id}/accept', { params: { path: { id: gateId } } })),
			done
		);
	const reject = (e: SubmitEvent) => {
		e.preventDefault();
		return act(
			() =>
				unwrap(
					api.POST('/api/case-proposals/{id}/reject', {
						params: { path: { id: gateId } },
						body: { note: keepNote }
					})
				),
			'The case goes on.'
		);
	};
</script>

{#if c && proposal}
	{#if rescope}
		<div class="flex flex-1 flex-col gap-5 px-(--pad,0px) pt-1 text-sm">
			<p class="text-[13px] leading-5 text-muted-foreground">
				<span class="font-medium text-foreground">{who} proposes to change the plan</span>
				{#if proposal.createdAt}, <Ago at={proposal.createdAt} />{/if}.
			</p>
			<Section title="Why it wants a revised plan">
				<Prose text={proposal.reason} lines={5} />
			</Section>

			<DecisionBar>
				{#snippet note()}
					{#if closing}
						The Architect drafts a revised plan of the case in its repository. Approving it cancels
						the old plan's tasks that haven't shipped yet, and takes over their work.
					{:else if keeping}
						The case and its tasks go on as they were. Your note is told to its next run, so it
						stops proposing this.
					{:else}
						An agent only proposes; you decide. Ask the Architect to revise the plan the case is
						carrying out, or keep it going with a note its next run reads.
					{/if}
				{/snippet}
				{#if closing}
					<form
						class="flex flex-[1_1_100%] flex-col gap-2"
						onsubmit={() => accept('A revised plan is being drafted.')}
					>
						<p class="text-[13px] leading-5 text-muted-foreground">
							The old plan keeps its merged work; its unfinished tasks are cancelled when you
							approve the revised plan.
						</p>
						<div class="flex justify-end gap-2">
							<Button type="button" variant="ghost" onclick={() => (closing = false)}>
								Cancel
							</Button>
							<Button type="submit" disabled={busy}>Ask the Architect</Button>
						</div>
					</form>
				{:else if keeping}
					<form class="flex flex-[1_1_100%] flex-col gap-2" onsubmit={reject}>
						<Textarea
							bind:value={keepNote}
							maxlength={1000}
							rows={2}
							aria-label="Why not revise the plan?"
							placeholder="Say why the case goes on as it is, so its next run knows. (Optional)"
						/>
						<div class="flex justify-end gap-2">
							<Button type="button" variant="ghost" onclick={() => (keeping = false)}>
								Cancel
							</Button>
							<Button type="submit" variant="outline" disabled={busy}>Not now</Button>
						</div>
					</form>
				{:else}
					<HintButton
						variant="outline"
						disabled={busy}
						hint="The case goes on as it was. Your note is given to the case's next run, so it stops proposing this."
						onclick={() => (keeping = true)}
					>
						Not now
					</HintButton>
					<HintButton
						disabled={busy}
						hint="The Architect drafts a revised plan of the case, with a design to approve. Approving it cancels the old plan's unfinished tasks and starts the revised plan's. The old plan's merged work stands."
						onclick={() => (closing = true)}
					>
						Ask the Architect
					</HintButton>
				{/if}
			</DecisionBar>
		</div>
	{:else}
		<div class="flex flex-1 flex-col gap-5 px-(--pad,0px) pt-1 text-sm">
			<p class="text-[13px] leading-5 text-muted-foreground">
				<span class="font-medium text-foreground">{who} proposes to stop the case</span>
				{#if proposal.createdAt}, <Ago at={proposal.createdAt} />{/if}.
			</p>
			<Section title="Why it wants to stop">
				<Prose text={proposal.reason} lines={5} />
			</Section>

			<DecisionBar>
				{#snippet note()}
					{#if closing}
						The reason above becomes the case's close reason, under your name. Nothing more is
						started or pushed in it.
					{:else if keeping}
						The case and its tasks go on as they were. Your note is told to its next run, so it
						stops proposing this.
					{:else}
						An agent only proposes; you decide. Close the case with the reason above, or keep it
						going with a note its next run reads.
					{/if}
				{/snippet}
				{#if closing}
					<form class="flex flex-[1_1_100%] flex-col gap-2" onsubmit={() => accept('Case closed.')}>
						<p class="text-[13px] leading-5 text-muted-foreground">
							Nothing is cancelled: runs finish, and pushed branches stay on GitHub.
						</p>
						<div class="flex justify-end gap-2">
							<Button type="button" variant="ghost" onclick={() => (closing = false)}>
								Cancel
							</Button>
							<Button type="submit" variant="destructive" disabled={busy}>Close the case</Button>
						</div>
					</form>
				{:else if keeping}
					<form class="flex flex-[1_1_100%] flex-col gap-2" onsubmit={reject}>
						<Textarea
							bind:value={keepNote}
							maxlength={1000}
							rows={2}
							aria-label="Why keep it going?"
							placeholder="Say why the case goes on, so its next run knows. (Optional)"
						/>
						<div class="flex justify-end gap-2">
							<Button type="button" variant="ghost" onclick={() => (keeping = false)}>
								Cancel
							</Button>
							<Button type="submit" variant="outline" disabled={busy}>Keep it going</Button>
						</div>
					</form>
				{:else}
					<HintButton
						variant="outline"
						disabled={busy}
						hint="The case goes on as it was. Your note is given to the case's next run, so it stops proposing this."
						onclick={() => (keeping = true)}
					>
						Keep it going
					</HintButton>
					<HintButton
						variant="destructive"
						disabled={busy}
						hint="Closes the case with the agent's reason as its close reason, under your name. Nothing more is started or pushed in it."
						onclick={() => accept('Case closed.')}
					>
						Close the case
					</HintButton>
				{/if}
			</DecisionBar>
		</div>
	{/if}
{:else if query.isPending}
	<p class="px-(--pad,0px) py-4 text-sm text-muted-foreground">Loading…</p>
{/if}
