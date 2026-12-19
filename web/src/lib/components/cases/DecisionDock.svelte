<script lang="ts">
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import AgentBadge from '#lib/components/AgentBadge.svelte';
	import { gateLabels, stageStanding } from '#lib/cases.js';
	import { ackOutbox, rejectOutbox } from '#lib/outbox.js';
	import { engineerQuestionsQuery, outboxQuery } from '#lib/queries.js';
	import { cn } from '#lib/utils.js';
	import type { Case, CaseGate } from '#lib/api/client.js';

	// The case's decision dock (D101′s "one place to decide" on the case's page): one slim bar,
	// always in view under the head with the rail, that says exactly what waits for a person and
	// carries the decision itself where the case's data can decide from the bar. A push to ack, a
	// fix for failing checks and a review to post are decided here (the outbox's item is
	// everything they need); what needs the stage's detail — a design to approve, a question, a
	// pull request to open, dependencies, a finding that still holds — names it and jumps there.
	// With nothing waiting it says where the case stands, so the bar is the answer to "what needs
	// me?" even before the story below is read. `a` and `r` decide an outbox-kind from the bar.
	let { c }: { c: Case } = $props();

	const qc = useQueryClient();

	// The waits in the order Work shows them: oldest first. A case waits on at most its gates; a
	// gate of a kind that is in flight and not yet decided still waits.
	const gate = $derived<CaseGate | null>(
		[...(c.gates ?? [])].sort((a, b) => a.createdAt.localeCompare(b.createdAt))[0] ?? null
	);
	const outboxish = $derived(
		!!gate && (gate.kind === 'ack' || gate.kind === 'fix' || gate.kind === 'post')
	);

	const outbox = createQuery(() => ({
		...outboxQuery('pending'),
		enabled: outboxish
	}));
	const questions = createQuery(() => ({
		...engineerQuestionsQuery(),
		enabled: gate?.kind === 'question'
	}));

	const item = $derived((outbox.data ?? []).find((o) => o.id === gate?.id) ?? null);

	// What the decision is about, in a few words for the bar: the model's option count for a
	// design, the engineer's question, the push or the command; what a gate's own title says.
	const ask = $derived.by(() => {
		const g = gate;
		if (!g) return '';
		switch (g.kind) {
			case 'design': {
				const n = c.design?.versions.at(-1)?.options.length ?? 0;
				return `${n} ${n === 1 ? 'option' : 'options'} to choose from`;
			}
			case 'question':
				return (questions.data ?? []).find((q) => q.changeSetId === g.id)?.question ?? g.title;
			case 'holds':
				return 'The Auditor still sees the finding';
			default:
				return g.title;
		}
	});

	// What the case is doing while nothing waits for a person.
	const standing = $derived.by(() => {
		if (gate) return '';
		if (c.status === 'closed') return `Closed${c.closeReason ? ` — ${c.closeReason}` : ''}`;
		if (c.state === 'failed')
			return 'A run failed and nothing moves — start it again or close the case';
		if (c.state === 'done') return 'Done — nothing waits.';
		const s = c.stages.find((x) => x.state !== 'done');
		return s ? `${s.label} · ${stageStanding(c, s)}` : 'Nothing is happening yet.';
	});

	function jump(stage: string) {
		document.getElementById(stage)?.scrollIntoView({ block: 'start', behavior: 'smooth' });
	}

	let busy = $state(false);
	let rejecting = $state(false);
	let reason = $state('');
	let sendBack = true;

	async function ack() {
		if (!item || busy) return;
		busy = true;
		await ackOutbox(qc, item);
		busy = false;
	}
	async function reject(e: SubmitEvent) {
		e.preventDefault();
		if (!item || busy) return;
		busy = true;
		if (await rejectOutbox(qc, item, reason, sendBack)) {
			rejecting = false;
			reason = '';
		}
		busy = false;
	}

	function onkeydown(e: KeyboardEvent) {
		if (!outboxish || !item || busy || e.metaKey || e.ctrlKey || e.altKey) return;
		const t = e.target as HTMLElement;
		if (t.closest('input, textarea, select, [contenteditable]')) return;
		if (e.key === 'a' && !rejecting) {
			e.preventDefault();
			void ack();
		} else if (e.key === 'r' && !rejecting) {
			e.preventDefault();
			rejecting = true;
		}
	}
</script>

<svelte:window {onkeydown} />

{#key gate?.id ?? c.status + c.state}
	<section
		aria-label={gate ? 'What waits for you' : 'Where the case stands'}
		class={cn(
			'flex min-h-12 animate-in flex-wrap items-center gap-x-4 gap-y-2 rounded-xl border px-4 py-2.5 duration-200 fade-in',
			gate ? 'border-attention/40 bg-attention-soft' : 'border-border bg-muted'
		)}
	>
		{#if gate}
			<span class="flex min-w-0 items-center gap-2.5">
				<AgentBadge role={gate.role} size="sm" />
				<span class="flex min-w-0 flex-col">
					<b class="text-[13px] leading-5 font-semibold text-warning">
						{gateLabels[gate.kind]}
					</b>
					<span class="truncate text-[12.5px] leading-4 text-muted-foreground">{ask}</span>
				</span>
			</span>
			<span class="flex-1"></span>
			{#if outboxish && item}
				{#if rejecting}
					<form onsubmit={reject} class="flex min-w-0 flex-[1_1_26rem] flex-col gap-2">
						<Textarea
							bind:value={reason}
							maxlength={1000}
							rows={2}
							aria-label="Why not?"
							placeholder="Why not? e.g. The fix belongs in the caller, not here."
						/>
						<div class="flex flex-wrap items-center justify-end gap-2">
							<span class="mr-auto text-[12px] leading-4 text-muted-foreground">
								Sent back, the Engineer goes on with your reason; dropped, the change ends here.
							</span>
							<Button type="button" variant="ghost" onclick={() => (rejecting = false)}>
								Cancel
							</Button>
							<Button
								type="submit"
								variant="destructive"
								disabled={busy || !reason.trim()}
								onclick={() => (sendBack = false)}
							>
								Drop the change
							</Button>
							<Button
								type="submit"
								disabled={busy || !reason.trim()}
								onclick={() => (sendBack = true)}
							>
								Send back to the Engineer
							</Button>
						</div>
					</form>
				{:else}
					<Button variant="outline" disabled={busy} onclick={() => (rejecting = true)}>
						Reject<kbd class="kbd">R</kbd>
					</Button>
					<Button disabled={busy} onclick={ack}>
						{gate.kind === 'post' ? 'Ack and post' : 'Ack and push'}
						<kbd class="kbd border-white/40 bg-transparent text-primary-foreground">A</kbd>
					</Button>
				{/if}
			{:else}
				<Button
					variant="outline"
					onclick={() => jump(gate.stage)}
					class="bg-background/60"
					aria-label="Go to the {gateLabels[gate.kind]} decision on the page"
				>
					{gate.kind === 'design'
						? 'See the options'
						: gate.kind === 'question'
							? 'Answer it'
							: gate.kind === 'pull'
								? 'Open the pull request'
								: gate.kind === 'dependencies'
									? 'Approve or reject'
									: gate.kind === 'holds'
										? 'Decide'
										: 'Decide'}
				</Button>
			{/if}
		{:else}
			<span class="flex items-center gap-2.5 text-[13px] leading-5 text-muted-foreground">
				<span
					class="size-2 rounded-full {c.status === 'closed'
						? 'bg-border'
						: c.state === 'done'
							? 'bg-success'
							: c.state === 'failed'
								? 'bg-destructive'
								: 'live-dot bg-primary'}"
					aria-hidden="true"
				></span>
				<span class="truncate">
					<b class="font-semibold text-foreground">
						{c.status === 'closed'
							? 'Case closed'
							: c.state === 'done'
								? 'Done'
								: 'Nothing waits for you'}
					</b>
					&nbsp;{standing}
				</span>
			</span>
		{/if}
	</section>
{/key}
