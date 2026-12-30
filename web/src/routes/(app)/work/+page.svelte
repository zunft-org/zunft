<script lang="ts">
	import { tick } from 'svelte';
	import { fade, fly } from 'svelte/transition';
	import { page } from '$app/state';
	import { afterNavigate, goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import type { ResolvedPathname } from '$app/types';
	import { createQuery } from '@tanstack/svelte-query';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import { Skeleton } from '#lib/components/ui/skeleton/index.js';
	import Inbox from '@lucide/svelte/icons/inbox';
	import ArrowRight from '@lucide/svelte/icons/arrow-right';
	import AgentBadge from '#lib/components/AgentBadge.svelte';
	import LiveBand from '#lib/components/cases/LiveBand.svelte';
	import CaseHead from '#lib/components/cases/CaseHead.svelte';
	import StageRail from '#lib/components/cases/StageRail.svelte';
	import StageStrip from '#lib/components/cases/StageStrip.svelte';
	import GateDetail from '#lib/components/cases/GateDetail.svelte';
	import StuckDetail from '#lib/components/cases/StuckDetail.svelte';
	import BotReviewDetail from '#lib/components/BotReviewDetail.svelte';
	import StageMark from '#lib/components/cases/StageMark.svelte';
	import LooseDependency from '#lib/components/LooseDependency.svelte';
	import FindingDetail from '#lib/components/FindingDetail.svelte';
	import ConfirmQueue from '#lib/components/ConfirmQueue.svelte';
	import Segmented from '#lib/components/Segmented.svelte';
	import CappedList from '#lib/components/CappedList.svelte';
	import QueueTable from '#lib/components/QueueTable.svelte';
	import RepoPicker from '#lib/components/relations/RepoPicker.svelte';
	import { buttonVariants } from '#lib/components/ui/button/index.js';
	import SearchX from '@lucide/svelte/icons/search-x';
	import type {
		AwaitingPull,
		Case,
		CaseGate,
		DependencyRequest,
		Finding
	} from '#lib/api/client.js';
	import {
		awaitingBotPullsQuery,
		casesQuery,
		dependencyRequestsQuery,
		engineerQuestionsQuery,
		newFindingsQuery,
		pendingJudgementsQuery
	} from '#lib/queries.js';
	import {
		blocksAgent,
		caseOrigin,
		columns,
		gateFacts,
		gateLabels,
		stageColor,
		type GateFacts
	} from '#lib/cases.js';
	import { shortName } from '#lib/relations.js';
	import { navCounts } from '#lib/counts.svelte.js';
	import { formatDateTime, shortAge } from '#lib/format.js';
	import { isWide } from '#lib/wide.js';
	import { severityOf, verdictLabel, verdictTone } from '#lib/present.js';
	import { cn } from '#lib/utils.js';

	// Work (D101, D106): every case from its trigger to done, and everything that waits for a
	// person, in one window that never scrolls as a whole. The agents at work on a band, then what
	// waits for people as a queue with the selected case beside it; cases that are stuck, new
	// findings nobody took on, knowledge to confirm, the pipeline by stage, and what ended this
	// week. The tab and the selection live in the address, so Back returns to them.
	type Tab = 'needs' | 'stuck' | 'findings' | 'confirm' | 'pipeline' | 'done';
	const isTab = (t: string | null): t is Tab =>
		t === 'needs' ||
		t === 'stuck' ||
		t === 'findings' ||
		t === 'confirm' ||
		t === 'pipeline' ||
		t === 'done';
	const param = (k: string) => page.url.searchParams.get(k);

	// Changes the address in place: the page doesn't jump to its top, and the keyboard's focus
	// stays where it is.
	function to(changes: Record<string, string | null>) {
		const q = new URLSearchParams(page.url.search);
		for (const [k, v] of Object.entries(changes)) {
			if (v === null) q.delete(k);
			else q.set(k, v);
		}
		const qs = q.toString();
		void goto(`${resolve('/(app)/work')}${qs ? `?${qs}` : ''}` as ResolvedPathname, {
			replace: true,
			reset: false
		});
	}

	const cases = createQuery(() => casesQuery());
	// A queue that changes live: rows enter and leave with a short fade, off for people who
	// asked for less motion (the guard the page's other motion honours too).
	const calm =
		typeof matchMedia === 'undefined'
			? false
			: matchMedia('(prefers-reduced-motion: reduce)').matches;
	const counts = navCounts();
	const findings = createQuery(() => newFindingsQuery());
	const judgements = createQuery(() => pendingJudgementsQuery());
	const dependencies = createQuery(() => dependencyRequestsQuery());
	const awaitingPulls = createQuery(() => awaitingBotPullsQuery());

	const all = $derived(cases.data ?? []);
	const open = $derived(all.filter((c) => c.status === 'open'));

	// A lens over Work: a search text, a repository and the kinds pressed, so "everything about
	// pske-clusters?" reads from one tab to the next. The repository is in the address, like the
	// Run list's own filter; the text and the kinds stay in the page, as the Findings page keeps
	// its own fields.
	const repository = $derived(param('repo') ?? '');
	let q = $state('');
	let kinds = $state<Record<string, boolean>>({});
	let severities = $state<Record<string, boolean>>({});
	const anyKind = $derived(Object.keys(kinds).some((k) => kinds[k]));
	const anySeverity = $derived(Object.keys(severities).some((s) => severities[s]));
	const filtered = $derived(!!q.trim() || !!repository || anyKind || anySeverity);
	const inRepos = $derived((repos: string[]) => !repository || repos.includes(repository));
	const qAll = $derived((...fields: Array<string | null | undefined>) => {
		const t = q.trim().toLowerCase();
		return !t || fields.some((f) => f && f.toLowerCase().includes(t));
	});
	const kindOn = $derived((k: string) => !anyKind || !!kinds[k]);
	const sevOn = $derived((s: string) => !anySeverity || !!severities[s]);
	// The repositories the queues name, for the picker: Work's own, not the catalog's.
	const repoOptions = $derived(
		[...new Set(all.flatMap((c) => c.repos))].sort().map((r) => ({ id: r, name: r }))
	);
	function clearFilters() {
		kinds = {};
		severities = {};
		q = '';
		void to({ repo: null });
	}

	// What waits for a person: a case, one row no matter how many of its gates wait, a dependency
	// request no open case lists, or a pull request a bot opened, whose review an engineer starts
	// here. First what an agent can't go on without, longest wait first; then finished work that
	// waits to leave, the gravest finding first; then what belongs to no case. The columns of a
	// case's row speak of the gate it leads with; its other gates are named in the sub-line and
	// decided one by one in the detail.
	type CasePick = { kind: 'case'; c: Case; gates: CaseGate[]; facts: GateFacts };
	type DependencyPick = { kind: 'dependencies'; request: DependencyRequest };
	type BotReviewPick = { kind: 'bots'; pull: AwaitingPull };
	type Pick = CasePick | DependencyPick | BotReviewPick;
	const pickId = (p: Pick) =>
		p.kind === 'case' ? p.c.id : p.kind === 'dependencies' ? p.request.id : p.pull.id;

	// A case's gates oldest first, so the row's lead gate and the detail's order are the same.
	// The lead is the oldest gate an agent can't go on without; finished work leads only where
	// nothing blocks.
	const gatesOf = (c: Case) => [...c.gates].sort((a, b) => a.createdAt.localeCompare(b.createdAt));
	const leadGate = (gates: CaseGate[]) => gates.find((g) => blocksAgent(g)) ?? gates[0];

	const allCases = $derived<CasePick[]>(
		open
			.filter((c) => c.gates.length)
			.map((c) => {
				const gates = gatesOf(c);
				return { kind: 'case' as const, c, gates, facts: gateFacts(c, leadGate(gates)) };
			})
	);
	const rank = { high: 0, medium: 1, low: 2 } as const;
	const byWait = (a: CasePick, b: CasePick) =>
		leadGate(a.gates).createdAt.localeCompare(leadGate(b.gates).createdAt);
	const waits = $derived(
		allCases.filter(
			(p) =>
				inRepos(p.c.repos) &&
				(!anyKind || p.gates.some((g) => kinds[g.kind])) &&
				qAll(p.c.title, p.c.summary, ...p.gates.map((g) => gateLabels[g.kind]), ...p.c.repos)
		)
	);
	const blocking = $derived(waits.filter((p) => p.gates.some((g) => blocksAgent(g))).sort(byWait));
	const ready = $derived(
		waits
			.filter((p) => !p.gates.some((g) => blocksAgent(g)))
			.sort(
				(a, b) =>
					rank[a.facts.severity ?? 'medium'] - rank[b.facts.severity ?? 'medium'] || byWait(a, b)
			)
	);
	// A row's sub-line: what the case leads with, then its other gates — "and N more" where they
	// ask the same thing, the other kinds named where they don't.
	function waitSummary(p: CasePick): string {
		const [lead, ...rest] = p.gates;
		if (!rest.length) return gateLabels[lead.kind];
		if (rest.every((g) => g.kind === lead.kind))
			return `${gateLabels[lead.kind]}, and ${rest.length} more`;
		const others = [...new Set(rest.map((g) => gateLabels[g.kind]))];
		return `${gateLabels[lead.kind]}, and ${others.join(', and ')}`;
	}
	// Dependency requests that no open case lists (D125): the server says for each one that waits
	// whether a case does, so each is in one place here. Their runs belong to no case (the
	// Indexer's, an audit), or their case ended; no agent waits for the decision. One matches
	// against the search text, its repository and the 'dependencies' kind.
	const looseDependenciesAll = $derived((dependencies.data ?? []).filter((d) => !d.caseId));
	const looseDependencies = $derived(
		looseDependenciesAll.filter(
			(d) => inRepos([d.repo]) && kindOn('dependencies') && qAll(d.command, d.repo)
		)
	);
	// Pull requests a bot opened, waiting for an engineer to start their review in Zunft (D155):
	// QA doesn't review a bot's change on its own. The server keeps the queue; they fold into the
	// same list, under the workers' group, with their own kind to filter by.
	const botPullsAll = $derived(awaitingPulls.data ?? []);
	const botPulls = $derived(
		botPullsAll.filter(
			(p) => inRepos([p.repo]) && kindOn('bots') && qAll(p.title, p.repo, p.author)
		)
	);
	const flat = $derived<Pick[]>([
		...blocking,
		...ready,
		...looseDependencies.map((request) => ({ kind: 'dependencies' as const, request })),
		...botPulls.map((pull) => ({ kind: 'bots' as const, pull }))
	]);

	// Open cases nothing moves in any more: a run failed and nobody decided what next.
	const allStuck = $derived(open.filter((c) => !c.gates.length && c.state === 'failed'));
	const stuck = $derived(
		allStuck
			.filter((c) => inRepos(c.repos) && kindOn(c.kind) && qAll(c.title, c.summary, ...c.repos))
			.sort((a, b) => b.updatedAt.localeCompare(a.updatedAt))
	);
	// Findings no case covers yet: new ones without a task, and those the Compactor thinks are
	// handled elsewhere.
	const allTriage = $derived.by(() => {
		const out: Finding[] = (findings.data ?? []).filter((f) => !f.task);
		for (const j of judgements.data ?? []) {
			if (!out.some((f) => f.id === j.finding.id)) out.push(j.finding);
		}
		return out.sort(
			(a, b) => rank[a.severity] - rank[b.severity] || b.firstSeen.localeCompare(a.firstSeen)
		);
	});
	const triage = $derived(
		allTriage.filter(
			(f) =>
				(!repository || f.repo === repository) &&
				sevOn(f.severity) &&
				qAll(f.title, f.repo, f.domain, f.explanation)
		)
	);
	const allEnded = $derived(all.filter((c) => c.status !== 'open'));
	const ended = $derived(
		allEnded
			.filter((c) => inRepos(c.repos) && kindOn(c.kind) && qAll(c.title, c.summary, ...c.repos))
			.sort((a, b) => (b.endedAt ?? b.updatedAt).localeCompare(a.endedAt ?? a.updatedAt))
	);

	// Without a tab in the address, Work opens on what waits for you, or on the pipeline when
	// nothing does.
	const tab = $derived<Tab>(
		isTab(param('tab'))
			? (param('tab') as Tab)
			: cases.isPending || flat.length
				? 'needs'
				: 'pipeline'
	);
	const tabs = $derived<{ id: Tab; label: string; count: number; tone?: 'attention' | 'bad' }[]>([
		{
			id: 'needs',
			label: 'Needs you',
			count: allCases.length + looseDependenciesAll.length + botPullsAll.length,
			tone: 'attention'
		},
		{ id: 'stuck', label: 'Stuck', count: allStuck.length, tone: 'bad' },
		{ id: 'findings', label: 'New findings', count: allTriage.length },
		{ id: 'confirm', label: 'To confirm', count: counts.review },
		{ id: 'pipeline', label: 'Pipeline', count: open.length },
		{ id: 'done', label: 'Done this week', count: allEnded.length }
	]);
	// The kinds and severities pressed belong to one tab's queue, so a queue change drops them;
	// the search text and repository ride across the tabs.
	function showTab(t: Tab) {
		kinds = {};
		severities = {};
		void to({ tab: t });
	}

	// The selected decision and finding. They change at once, and the address follows, so holding
	// a key down moves as fast as the key repeats; Back and Forward bring their selection along.
	let picked = $state(param('item'));
	let pickedFinding = $state(param('finding'));
	let pickedStuck = $state(param('stuck'));
	afterNavigate(({ type }) => {
		if (type !== 'popstate') return;
		picked = param('item');
		pickedFinding = param('finding');
		pickedStuck = param('stuck');
	});
	function select(id: string) {
		picked = id;
		gateAt = 0;
		to({ item: id });
	}
	function selectFinding(id: string) {
		pickedFinding = id;
		to({ finding: id });
	}
	function selectStuck(c: Case) {
		// A narrow window has no room for the case beside the list: its page opens instead.
		if (!isWide()) {
			void goto(caseHref(c));
			return;
		}
		pickedStuck = c.id;
		to({ stuck: c.id });
	}

	// When the selected decision leaves the queue (decided here, or by someone else), the one that
	// takes its place is selected, not the first.
	let lastIndex = $state(0);
	const current = $derived(
		flat.find((p) => pickId(p) === picked) ?? flat[Math.min(lastIndex, flat.length - 1)] ?? null
	);
	const currentId = $derived(current ? pickId(current) : null);
	// Of a case's gates, the one the detail shows and the keys act on. The pills above the gate
	// switch it; a new or smaller case starts at its first gate. The decisions whose detail binds
	// A and R (OutboxDetail's ack and fix, a review to post, a dependency request, a bot's pull
	// request): the hints say only what the keys do.
	let gateAt = $state(0);
	const shownAt = $derived(
		current?.kind === 'case' ? Math.min(gateAt, current.gates.length - 1) : 0
	);
	const shownGate = $derived(current?.kind === 'case' ? current.gates[shownAt] : null);
	const keysHelp = $derived(
		current?.kind === 'bots' ||
			current?.kind === 'dependencies' ||
			(!!shownGate && ['ack', 'fix', 'post', 'dependencies'].includes(shownGate.kind))
	);
	let gateCase: string | null = null;
	$effect(() => {
		const c = current?.kind === 'case' ? current : null;
		if (c && c.c.id !== gateCase) gateAt = 0;
		gateCase = c ? c.c.id : null;
		if (c) gateAt = Math.min(gateAt, c.gates.length - 1);
	});
	$effect(() => {
		const i = flat.findIndex((p) => pickId(p) === picked);
		if (i >= 0) lastIndex = i;
		else if (picked && current) select(pickId(current));
	});

	const finding = $derived(triage.find((f) => f.id === pickedFinding) ?? triage[0] ?? null);
	const stuckCase = $derived(stuck.find((c) => c.id === pickedStuck) ?? stuck[0] ?? null);

	// The question an Engineer asked, for its line in the queue.
	const questions = createQuery(() => ({
		...engineerQuestionsQuery(),
		enabled: blocking.some((p) => p.gates.some((g) => g.kind === 'question'))
	}));
	function needsText(p: CasePick): string {
		const g = leadGate(p.gates);
		switch (g.kind) {
			case 'design': {
				const options = p.c.design?.versions.at(-1)?.options.length ?? 0;
				return options ? `${options} ${options === 1 ? 'option' : 'options'} to choose from` : '';
			}
			case 'question':
				return (questions.data ?? []).find((q) => q.changeSetId === g.id)?.question ?? '';
			case 'holds':
				return 'The Auditor still sees the finding';
		}
		return '';
	}

	const caseHref = (c: Case) => resolve('/(app)/work/cases/[id]', { id: c.id });
	function choose(p: Pick) {
		// A narrow window has no room for the decision beside the queue: its case opens instead,
		// or the page of what belongs to no case.
		if (isWide()) select(pickId(p));
		else if (p.kind === 'case') void goto(caseHref(p.c));
		else if (p.kind === 'dependencies')
			void goto(resolve('/(app)/work/dependencies/[id]', { id: p.request.id }));
		else window.open(p.pull.url, '_blank', 'noopener');
	}
	function chooseFinding(f: Finding) {
		if (isWide()) selectFinding(f.id);
		else void goto(`${resolve('/(app)/knowledge/findings')}?id=${f.id}` as ResolvedPathname);
	}

	// The selection stays in view in its list, and what it opens starts at its top.
	let listEl = $state<HTMLElement | null>(null);
	let detailEl = $state<HTMLElement | null>(null);
	$effect(() => {
		const id =
			tab === 'needs'
				? currentId
				: tab === 'findings'
					? (finding?.id ?? null)
					: tab === 'stuck'
						? (stuckCase?.id ?? null)
						: null;
		if (!id) return;
		void tick().then(() => {
			listEl
				?.querySelector(`[data-item="${CSS.escape(id)}"]`)
				?.scrollIntoView({ block: 'nearest' });
			if (detailEl) detailEl.scrollTop = 0;
		});
	});

	// j/k or the arrow keys move through the queue or the findings; o opens the case.
	function onkeydown(e: KeyboardEvent) {
		if (e.metaKey || e.ctrlKey || e.altKey) return;
		const t = e.target as HTMLElement;
		if (t.closest('input, textarea, select, [contenteditable], [role="dialog"]')) return;
		const step = ['j', 'ArrowDown'].includes(e.key) ? 1 : ['k', 'ArrowUp'].includes(e.key) ? -1 : 0;
		if (tab === 'needs' && current) {
			const next = step ? flat[flat.indexOf(current) + step] : null;
			if (next) {
				e.preventDefault();
				select(pickId(next));
			} else if (e.key === 'o' && current.kind === 'case') {
				void goto(caseHref(current.c));
			}
		} else if (tab === 'findings' && finding && step) {
			const next = triage[triage.indexOf(finding) + step];
			if (next) {
				e.preventDefault();
				selectFinding(next.id);
			}
		} else if (tab === 'stuck' && stuckCase) {
			const next = step ? stuck[stuck.indexOf(stuckCase) + step] : null;
			if (next) {
				e.preventDefault();
				selectStuck(next);
			} else if (e.key === 'o') {
				void goto(caseHref(stuckCase));
			}
		}
	}

	// The pipeline: every open case in the lane of its earliest unfinished stage. A long lane
	// shows its first cases and how many more (each lane's CappedList owns that state).
	const shown = 6;
	const board = $derived.by(() => {
		const urgency = (c: Case) => (c.gates.length ? 0 : c.state === 'failed' ? 1 : 2);
		return columns.map((col) => ({
			...col,
			cases: open
				.filter(
					(c) => c.column === col.id && inRepos(c.repos) && qAll(c.title, c.summary, ...c.repos)
				)
				.sort((a, b) => urgency(a) - urgency(b) || b.updatedAt.localeCompare(a.updatedAt))
		}));
	});
	// What a case's card says about where it stands, in a few words.
	const standing = (c: Case) =>
		c.gates.length
			? gateLabels[c.gates[0].kind] + (c.gates.length > 1 ? ` and ${c.gates.length - 1} more` : '')
			: c.summary;
	const stateDot: Record<string, string> = {
		you: 'bg-attention',
		active: 'bg-primary live-dot text-primary',
		failed: 'bg-destructive',
		ci: 'bg-muted-foreground/50'
	};

	// The chips of a tab's queue: the kinds that exist in it, each with its count; a queue with
	// nothing of a kind offers no chip for it.
	const gateOrder = [
		'design',
		'question',
		'holds',
		'dependencies',
		'ack',
		'fix',
		'pull',
		'post'
	] as const;
	const caseKindOrder = ['task', 'finding', 'review'] as const;
	const severityOrder = ['high', 'medium', 'low'] as const;
	const gateShort: Record<string, string> = {
		design: 'Design',
		question: 'Question',
		holds: 'Holds',
		dependencies: 'Deps',
		ack: 'Ack',
		fix: 'Fix',
		pull: 'Pull',
		post: 'Post',
		bots: 'Bot PRs'
	};
	const needsChipCounts = $derived.by(() => {
		const out: Record<string, number> = {};
		for (const p of allCases)
			for (const k of new Set(p.gates.map((g) => g.kind))) out[k] = (out[k] ?? 0) + 1;
		if (looseDependenciesAll.length)
			out.dependencies = (out.dependencies ?? 0) + looseDependenciesAll.length;
		if (botPullsAll.length) out.bots = botPullsAll.length;
		return out;
	});
	const needsChips = $derived(([...gateOrder, 'bots'] as const).filter((k) => needsChipCounts[k]));
	const sevChipCounts = $derived.by(() => {
		const out: Record<string, number> = {};
		for (const f of allTriage) out[f.severity] = (out[f.severity] ?? 0) + 1;
		return out;
	});
	const kindChipCounts = $derived.by(() => {
		const src = tab === 'stuck' ? allStuck : allEnded;
		const out: Record<string, number> = {};
		for (const c of src) out[c.kind] = (out[c.kind] ?? 0) + 1;
		return out;
	});
	const matchCount = $derived(
		tab === 'needs'
			? flat.length
			: tab === 'stuck'
				? stuck.length
				: tab === 'findings'
					? triage.length
					: tab === 'done'
						? ended.length
						: tab === 'pipeline'
							? board.reduce((n, l) => n + l.cases.length, 0)
							: 0
	);
	const totalCount = $derived(
		tab === 'needs'
			? allCases.length + looseDependenciesAll.length + botPullsAll.length
			: tab === 'stuck'
				? allStuck.length
				: tab === 'findings'
					? allTriage.length
					: tab === 'done'
						? allEnded.length
						: tab === 'pipeline'
							? open.length
							: counts.review
	);
	const field =
		'h-8 rounded-lg border border-input bg-background px-2.5 text-[13px] outline-none focus-visible:ring-2 focus-visible:ring-ring/50';
	const chip = (on: boolean) =>
		cn(buttonVariants({ variant: on ? 'default' : 'outline' }), 'gap-1.5 px-2.5 text-[13px]');
	const chipCount = (on: boolean) =>
		cn(
			'text-[11px] font-semibold tabular-nums',
			on ? 'text-primary-foreground/80' : 'text-muted-foreground'
		);

	const sevText = (s?: string | null) => severityOf(s).text;
	const sevDot = (s?: string | null) => severityOf(s).dot;
	const stateTone: Record<string, string> = {
		you: 'text-warning',
		active: 'text-primary',
		failed: 'text-destructive',
		done: 'text-success'
	};

	const td =
		'border-b border-border/60 px-2 py-2 align-middle transition-colors first:pl-(--gx) last:pr-5 last:text-right group-hover:bg-muted group-data-[sel=true]:bg-secondary';
	const groupTitle =
		'sticky top-0 z-10 flex items-center gap-2.5 border-b bg-muted px-(--gx) py-2 text-[15px] leading-6 font-bold';
	const groupCount =
		'rounded-full bg-background px-2 font-sans text-xs leading-5 font-semibold tracking-normal tabular-nums';
	const groupNote =
		'ml-auto truncate pr-1 pl-4 font-sans text-xs leading-5 font-normal tracking-normal text-muted-foreground';
</script>

<svelte:head><title>Work · Zunft</title></svelte:head>
<svelte:window {onkeydown} />

{#snippet severity(s: 'low' | 'medium' | 'high' | null)}
	{#if s}
		<span class={cn('inline-flex items-center gap-1.5 font-semibold capitalize', sevText(s))}>
			<span class={cn('size-2 rounded-full', sevDot(s))} aria-hidden="true"></span>{s}
		</span>
	{:else}
		<span class="text-muted-foreground" aria-label="no finding">–</span>
	{/if}
{/snippet}

{#snippet age(iso: string)}
	<time datetime={iso} title={formatDateTime(iso)} class="text-muted-foreground tabular-nums">
		{shortAge(iso)}
	</time>
{/snippet}

{#snippet nothing(queue: 'needs' | 'stuck' | 'findings' | 'done')}
	<div class="grid flex-1 place-items-center p-8">
		<Empty.Root>
			<Empty.Header>
				<Empty.Media variant="icon"><SearchX /></Empty.Media>
				<Empty.Title>Nothing matches</Empty.Title>
				<Empty.Description>
					{queue === 'needs' && 'No decision waits here under these filters.'}
					{queue === 'stuck' && 'No failed case matches these filters.'}
					{queue === 'findings' && 'No new finding matches these filters.'}
					{queue === 'done' && 'Nothing ended this week matches these filters.'}
					<button
						type="button"
						class="mt-3 block font-semibold text-primary hover:underline"
						onclick={clearFilters}
					>
						Clear the filters
					</button>
				</Empty.Description>
			</Empty.Header>
		</Empty.Root>
	</div>
{/snippet}

<div class="fill-window">
	<h1 class="sr-only">Work</h1>
	<LiveBand />

	{#if cases.isSuccess && all.length === 0}
		<!-- A brand-new Zunft: where the first work comes from, in the order it can. -->
		<div
			class="flex flex-wrap items-center gap-x-2 gap-y-1 border-b px-(--gx) py-2.5 text-[13px] leading-5 text-muted-foreground"
		>
			<span class="font-medium text-foreground">Nothing here yet.</span>
			<span>
				1 ·
				<a href={resolve('/(app)/settings/sources')} class="text-primary hover:underline">
					Connect a git server or add a repository
				</a>
			</span>
			<span>
				2 · the Indexer summarises it, then the Auditor looks for what should change —
				<a href={resolve('/(app)/knowledge')} class="text-primary hover:underline">
					watch them on the map
				</a>
			</span>
			<span>3 · what they find waits here for you, as cases.</span>
		</div>
	{/if}

	<div
		class="flex min-h-13 shrink-0 flex-wrap items-center gap-x-3 gap-y-2 border-b px-(--gx) py-2"
	>
		<Segmented label="Show" value={tab} onchange={showTab} items={tabs} />
		<input
			type="search"
			bind:value={q}
			placeholder="Search the work"
			aria-label="Search the work"
			class={cn(field, 'w-52 max-w-full')}
		/>
		<RepoPicker
			repos={repoOptions}
			value={repository || null}
			label="Go to a repository"
			placeholder="Go to a repository"
			onpick={(id) => to({ repo: id })}
			onclear={() => to({ repo: null })}
			class="w-44 max-w-full"
		/>
		{#if tab === 'needs'}
			<div role="group" aria-label="What it needs" class="flex flex-wrap gap-1">
				{#each needsChips as k (k)}
					<button
						type="button"
						aria-pressed={!!kinds[k]}
						class={chip(!!kinds[k])}
						onclick={() => (kinds[k] = !kinds[k])}
					>
						{gateShort[k] ?? k}
						<span class={chipCount(!!kinds[k])}>{needsChipCounts[k]}</span>
					</button>
				{/each}
			</div>
		{:else if tab === 'findings'}
			<div role="group" aria-label="Severity" class="flex flex-wrap gap-1">
				{#each severityOrder as s (s)}
					{#if sevChipCounts[s]}
						<button
							type="button"
							aria-pressed={!!severities[s]}
							class={chip(!!severities[s])}
							onclick={() => (severities[s] = !severities[s])}
						>
							<span class={cn('h-0.5 w-4 rounded', sevDot(s))} aria-hidden="true"></span>
							{s[0].toUpperCase() + s.slice(1)}
							<span class={chipCount(!!severities[s])}>{sevChipCounts[s]}</span>
						</button>
					{/if}
				{/each}
			</div>
		{:else if tab === 'stuck' || tab === 'done'}
			<div role="group" aria-label="Case kind" class="flex flex-wrap gap-1">
				{#each caseKindOrder as k (k)}
					{#if kindChipCounts[k]}
						<button
							type="button"
							aria-pressed={!!kinds[k]}
							class={chip(!!kinds[k])}
							onclick={() => (kinds[k] = !kinds[k])}
						>
							{k[0].toUpperCase() + k.slice(1)}
							<span class={chipCount(!!kinds[k])}>{kindChipCounts[k]}</span>
						</button>
					{/if}
				{/each}
			</div>
		{/if}
		<span class="flex-1"></span>
		{#if filtered && tab !== 'confirm'}
			<span
				class="flex items-center gap-1.5 text-xs font-medium text-muted-foreground max-lg:hidden"
			>
				<span>{matchCount} of {totalCount} match</span>
				<button
					type="button"
					class="font-semibold text-primary hover:underline"
					onclick={clearFilters}
				>
					Clear
				</button>
			</span>
		{/if}
		{#if tab === 'needs' || tab === 'stuck' || tab === 'findings' || tab === 'confirm'}
			<div class="flex items-center gap-4 text-xs text-muted-foreground max-lg:hidden">
				<span class="flex items-center gap-1.5">
					<kbd class="kbd">J</kbd><kbd class="kbd">K</kbd>move
				</span>
				{#if tab === 'needs'}
					{#if current?.kind === 'bots'}
						<span class="flex items-center gap-1.5"><kbd class="kbd">A</kbd>start the review</span>
					{:else if keysHelp}
						<span class="flex items-center gap-1.5"><kbd class="kbd">A</kbd>ack</span>
						<span class="flex items-center gap-1.5"><kbd class="kbd">R</kbd>reject</span>
					{/if}
					<span class="flex items-center gap-1.5"><kbd class="kbd">O</kbd>open the case</span>
				{/if}
			</div>
		{/if}
		{#if filtered}
			<button
				type="button"
				class="text-xs font-semibold text-primary hover:underline lg:hidden"
				onclick={clearFilters}
			>
				Clear
			</button>
		{/if}
	</div>

	{#if cases.isPending}
		<div class="flex flex-col gap-3 px-(--gx) py-5" aria-busy="true" aria-label="Loading the cases">
			{#each { length: 6 }, i (i)}
				<Skeleton class="h-11 w-full max-w-3xl rounded-lg" />
			{/each}
		</div>
	{:else if tab === 'needs'}
		{#if flat.length === 0}
			{#if filtered}
				{@render nothing('needs')}
			{:else}
				<div class="grid flex-1 place-items-center p-8">
					<Empty.Root>
						<Empty.Header>
							<Empty.Media variant="icon"><Inbox /></Empty.Media>
							<Empty.Title>Nothing waits for you</Empty.Title>
							<Empty.Description>
								Designs, pushes, reviews to post, the Engineer's questions, dependencies and a bot's
								pull requests wait here until someone decides.
							</Empty.Description>
						</Empty.Header>
					</Empty.Root>
				</div>
			{/if}
		{:else}
			<div
				class="grid min-h-0 flex-1 lg:grid-cols-[minmax(0,45rem)_minmax(0,1fr)] lg:grid-rows-[minmax(0,1fr)]"
			>
				<nav
					bind:this={listEl}
					aria-label="Decisions"
					class="min-h-0 min-w-0 overflow-y-auto pb-6 lg:border-r"
				>
					{#if blocking.length}
						<h2 class={groupTitle}>
							An agent waits on you
							<span class={groupCount}>{blocking.length}</span>
							<span class={groupNote}>A run is paused until someone decides</span>
						</h2>
						<QueueTable
							heads={[
								{ label: 'Agent', class: 'w-[9%]', srOnly: true },
								{ label: 'Decision', class: 'w-[42%]' },
								{ label: 'What it needs', class: 'w-[38%]' },
								{ label: 'Waiting', class: 'w-[11%]' }
							]}
							items={blocking}
							selectedIndex={blocking.findIndex((p) => pickId(p) === currentId)}
							buttonClass="py-2 pr-5 pl-(--gx)"
						>
							{#snippet rows(visible)}
								{#each visible as p (p.c.id)}
									<tr
										data-item={p.c.id}
										data-sel={currentId === p.c.id}
										class="group cursor-pointer"
										transition:fade={{ duration: calm ? 0 : 140 }}
										onclick={() => choose(p)}
									>
										<td class={td}><AgentBadge role={leadGate(p.gates).role} size="sm" /></td>
										<th scope="row" class={cn(td, 'text-left font-normal')}>
											<button
												type="button"
												aria-current={currentId === p.c.id}
												class="block w-full text-left"
											>
												<span
													class="block truncate text-sm leading-5 font-medium group-data-[sel=true]:font-semibold"
												>
													{p.c.title}
												</span>
												<span class="block truncate text-xs leading-4 text-muted-foreground">
													<span class="font-semibold text-warning">{waitSummary(p)}</span>
													· {p.c.repos.map(shortName).join(', ')}
												</span>
											</button>
										</th>
										<td class={cn(td, 'truncate')}>
											{needsText(p) || leadGate(p.gates).title}
										</td>
										<td class={td}>{@render age(leadGate(p.gates).createdAt)}</td>
									</tr>
								{/each}
							{/snippet}
						</QueueTable>
					{/if}

					{#if ready.length}
						<h2 class={groupTitle}>
							Ready to push or post
							<span class={groupCount}>{ready.length}</span>
							<span class={groupNote}>Finished work that leaves Zunft with your ack</span>
						</h2>
						<QueueTable
							heads={[
								{ label: 'Agent', class: 'w-[9%]', srOnly: true },
								{ label: 'Decision', class: 'w-[40%]' },
								{ label: 'Severity', class: 'w-[13%]' },
								{ label: 'Change', class: 'w-[13%]' },
								{ label: 'QA', class: 'w-[14%]' },
								{ label: 'Waiting', class: 'w-[11%]' }
							]}
							items={ready}
							selectedIndex={ready.findIndex((p) => pickId(p) === currentId)}
							buttonClass="py-2 pr-5 pl-(--gx)"
						>
							{#snippet rows(visible)}
								{#each visible as p (p.c.id)}
									<tr
										data-item={p.c.id}
										data-sel={currentId === p.c.id}
										class="group cursor-pointer"
										transition:fade={{ duration: calm ? 0 : 140 }}
										onclick={() => choose(p)}
									>
										<td class={td}><AgentBadge role={leadGate(p.gates).role} size="sm" /></td>
										<th scope="row" class={cn(td, 'text-left font-normal')}>
											<button
												type="button"
												aria-current={currentId === p.c.id}
												class="block w-full text-left"
											>
												<span
													class="block truncate text-sm leading-5 font-medium group-data-[sel=true]:font-semibold"
												>
													{p.c.title}
												</span>
												<span class="block truncate text-xs leading-4 text-muted-foreground">
													<span class="font-semibold text-warning">{waitSummary(p)}</span>
													· {p.c.repos.map(shortName).join(', ')}
												</span>
											</button>
										</th>
										<td class={td}>{@render severity(p.facts.severity)}</td>
										<td class={td}>
											{#if p.facts.comments !== null}
												<span class="text-xs">
													{p.facts.comments}
													{p.facts.comments === 1 ? 'comment' : 'comments'}
												</span>
											{:else if p.facts.files}
												<span class="inline-flex gap-1.5 font-mono text-xs">
													<span class="text-success">+{p.facts.added}</span>
													<span class="text-destructive">−{p.facts.deleted}</span>
												</span>
											{:else}
												<span class="text-muted-foreground">–</span>
											{/if}
										</td>
										<td
											class={cn(
												td,
												'truncate font-medium',
												p.facts.verdict && verdictTone[p.facts.verdict]
											)}
										>
											{#if p.facts.verdict}
												{verdictLabel[p.facts.verdict]}
											{:else}
												<span class="font-normal text-muted-foreground">–</span>
											{/if}
										</td>
										<td class={td}>{@render age(leadGate(p.gates).createdAt)}</td>
									</tr>
								{/each}
							{/snippet}
						</QueueTable>
					{/if}

					{#if looseDependencies.length}
						<h2 class={groupTitle}>
							Dependencies for later runs
							<span class={groupCount}>{looseDependencies.length}</span>
							<span class={groupNote}>No open case waits for these</span>
						</h2>
						<CappedList
							items={looseDependencies}
							selectedIndex={current?.kind === 'dependencies'
								? looseDependencies.indexOf(current.request)
								: -1}
							buttonClass="py-2 pr-5 pl-(--gx)"
						>
							{#snippet rows(visible)}
								<ul class="text-[13px] leading-[18px]">
									{#each visible as d (d.id)}
										<li>
											<button
												type="button"
												data-item={d.id}
												data-sel={currentId === d.id}
												aria-current={currentId === d.id}
												onclick={() => choose({ kind: 'dependencies', request: d })}
												class="flex w-full items-center gap-3 border-b border-border/60 py-2 pr-5 pl-(--gx) text-left transition-colors hover:bg-muted data-[sel=true]:bg-secondary"
												transition:fly={{ duration: calm ? 0 : 140, y: 5 }}
											>
												<AgentBadge role={d.role} size="sm" />
												<span class="flex min-w-0 flex-1 flex-col">
													<span class="truncate font-mono text-[13px] leading-5 font-medium">
														{d.command}
													</span>
													<span class="truncate text-xs leading-4 text-muted-foreground">
														<span class="font-semibold text-warning">
															{gateLabels.dependencies}
														</span>
														· {d.repo}, in no open case
													</span>
												</span>
												{@render age(d.createdAt)}
											</button>
										</li>
									{/each}
								</ul>
							{/snippet}
						</CappedList>
					{/if}

					{#if botPulls.length}
						<h2 class={groupTitle}>
							Reviews a bot waits for
							<span class={groupCount}>{botPulls.length}</span>
							<span class={groupNote}>A bot opened these; a person starts their review here</span>
						</h2>
						<CappedList
							items={botPulls}
							selectedIndex={current?.kind === 'bots' ? botPulls.indexOf(current.pull) : -1}
							buttonClass="py-2 pr-5 pl-(--gx)"
						>
							{#snippet rows(visible)}
								<ul class="text-[13px] leading-[18px]">
									{#each visible as p (p.id)}
										<li>
											<button
												type="button"
												data-item={p.id}
												data-sel={currentId === p.id}
												aria-current={currentId === p.id}
												onclick={() => choose({ kind: 'bots', pull: p })}
												class="flex w-full items-center gap-3 border-b border-border/60 py-2 pr-5 pl-(--gx) text-left transition-colors hover:bg-muted data-[sel=true]:bg-secondary"
												transition:fly={{ duration: calm ? 0 : 140, y: 5 }}
											>
												<span class="flex min-w-0 flex-1 flex-col">
													<span class="truncate text-sm leading-5 font-medium">{p.title}</span>
													<span class="truncate text-xs leading-4 text-muted-foreground">
														<span class="font-semibold text-warning">{p.repo}</span>#{p.number},
														opened by {p.author}
														{p.reviewed ? ', new commits since the review' : ''}
													</span>
												</span>
												{@render age(p.updatedAt)}
											</button>
										</li>
									{/each}
								</ul>
							{/snippet}
						</CappedList>
					{/if}
				</nav>

				<section
					bind:this={detailEl}
					aria-label="The selected decision"
					class="min-h-0 min-w-0 flex-col overflow-y-auto max-lg:hidden lg:flex"
					style="--pad: 1.75rem"
				>
					{#if current?.kind === 'case'}
						{#key current.gates[shownAt].id}
							<div class="flex flex-1 animate-in flex-col duration-200 fade-in">
								<div class="flex flex-col gap-4 px-(--pad) pt-6 pb-4">
									<CaseHead c={current.c} as="h2">
										{#snippet kicker()}
											<AgentBadge role={current.gates[shownAt].role} size="sm" />
											<span class="text-xs font-semibold tracking-[0.06em] text-warning uppercase">
												{gateLabels[current.gates[shownAt].kind]}
											</span>
											<span class="flex-1"></span>
											<span class="text-xs tabular-nums">
												{shownAt + 1} of {current.gates.length}
											</span>
										{/snippet}
										{#snippet actions()}
											<a
												href={caseHref(current.c)}
												class="flex items-center gap-1 font-semibold text-primary hover:underline"
											>
												Open the case <ArrowRight class="size-3.5" />
											</a>
										{/snippet}
									</CaseHead>
									<StageRail c={current.c} />
								</div>
								{#if current.gates.length > 1}
									<div
										role="group"
										aria-label="The case's gates"
										class="flex flex-wrap items-center gap-2 px-(--pad) pb-4"
									>
										{#each current.gates as g, i (g.id)}
											<button
												type="button"
												aria-pressed={i === shownAt}
												class={cn(
													buttonVariants({ variant: i === shownAt ? 'default' : 'outline' }),
													'gap-1.5 px-2.5 text-[13px]'
												)}
												onclick={() => (gateAt = i)}
											>
												<AgentBadge role={g.role} size="sm" />
												{shortName(g.repo)}
												<span class="text-[11px] font-semibold opacity-80">
													{gateShort[g.kind] ?? g.kind}
												</span>
											</button>
										{/each}
									</div>
								{/if}
								<div class="flex flex-1 flex-col">
									<GateDetail
										gate={current.gates[shownAt]}
										caseId={current.c.id}
										finding={current.c.finding ?? null}
										keys
									/>
								</div>
							</div>
						{/key}
					{:else if current?.kind === 'dependencies'}
						{#key current.request.id}
							<div class="flex flex-1 animate-in flex-col pt-6 duration-200 fade-in">
								<LooseDependency item={current.request} keys>
									{#snippet kicker()}
										<AgentBadge role={current.request.role} size="sm" />
										<span class="text-xs font-semibold tracking-[0.06em] text-warning uppercase">
											{gateLabels.dependencies}
										</span>
										<span class="flex-1"></span>
										<span class="text-xs tabular-nums">
											{flat.indexOf(current) + 1} of {flat.length}
										</span>
									{/snippet}
								</LooseDependency>
							</div>
						{/key}
					{:else if current?.kind === 'bots'}
						{#key current.pull.id}
							<div class="flex flex-1 animate-in flex-col pt-6 duration-200 fade-in">
								<BotReviewDetail pull={current.pull} keys>
									{#snippet kicker()}
										<span class="text-xs font-semibold tracking-[0.06em] text-warning uppercase">
											{current.pull.repo}#{current.pull.number} waits for its review
										</span>
										<span class="flex-1"></span>
										<span class="text-xs tabular-nums">
											{flat.indexOf(current) + 1} of {flat.length}
										</span>
									{/snippet}
								</BotReviewDetail>
							</div>
						{/key}
					{/if}
				</section>
			</div>
		{/if}
	{:else if tab === 'stuck'}
		{#if stuck.length === 0}
			{#if filtered}
				{@render nothing('stuck')}
			{:else}
				<div class="grid flex-1 place-items-center p-8">
					<Empty.Root>
						<Empty.Header>
							<Empty.Title>Nothing is stuck</Empty.Title>
							<Empty.Description>
								A case shows here when a run failed and nothing moves in it any more, until someone
								starts the run again, adds work or closes the case.
							</Empty.Description>
						</Empty.Header>
					</Empty.Root>
				</div>
			{/if}
		{:else}
			<div
				class="grid min-h-0 flex-1 lg:grid-cols-[minmax(0,45rem)_minmax(0,1fr)] lg:grid-rows-[minmax(0,1fr)]"
			>
				<nav
					bind:this={listEl}
					aria-label="Stuck cases"
					class="min-h-0 min-w-0 overflow-y-auto pb-6 lg:border-r"
				>
					<h2 class={groupTitle}>
						A run failed and nothing moves
						<span class={groupCount}>{stuck.length}</span>
						<span class={groupNote}>Run it again, add a task or close the case</span>
					</h2>
					<QueueTable
						heads={[
							{ label: 'Agent', class: 'w-[9%]', srOnly: true },
							{ label: 'Case', class: 'w-[62%]' },
							{ label: 'Stuck in', class: 'w-[18%]' },
							{ label: 'Since', class: 'w-[11%]' }
						]}
						items={stuck}
						selectedIndex={stuck.indexOf(stuckCase)}
						buttonClass="py-2 pr-5 pl-(--gx)"
					>
						{#snippet rows(visible)}
							{#each visible as c (c.id)}
								{@const where = c.stages.find((s) => s.state === 'failed')}
								<tr
									data-item={c.id}
									data-sel={stuckCase?.id === c.id}
									class="group cursor-pointer"
									transition:fade={{ duration: calm ? 0 : 140 }}
									onclick={() => selectStuck(c)}
								>
									<td class={td}>
										<StageMark role={where?.role ?? 'github'} />
									</td>
									<th scope="row" class={cn(td, 'text-left font-normal')}>
										<button
											type="button"
											aria-current={stuckCase?.id === c.id}
											class="block w-full text-left"
										>
											<span
												class="block truncate text-sm leading-5 font-medium group-data-[sel=true]:font-semibold"
											>
												{c.title}
											</span>
											<span class="block truncate text-xs leading-4 text-muted-foreground">
												<span class="font-semibold text-destructive">{c.summary}</span>
												· {c.repos.map(shortName).join(', ') || 'no repository yet'}
											</span>
										</button>
									</th>
									<td class={td}>{where?.label ?? '–'}</td>
									<td class={td}>{@render age(c.updatedAt)}</td>
								</tr>
							{/each}
						{/snippet}
					</QueueTable>
				</nav>

				<section
					bind:this={detailEl}
					aria-label="The selected case"
					class="min-h-0 min-w-0 flex-col overflow-y-auto max-lg:hidden lg:flex"
					style="--pad: 1.75rem"
				>
					{#if stuckCase}
						{#key stuckCase.id}
							{@const where = stuckCase.stages.find((s) => s.state === 'failed')}
							<div class="flex flex-1 animate-in flex-col duration-200 fade-in">
								<div class="flex flex-col gap-4 px-(--pad) pt-6 pb-4">
									<CaseHead c={stuckCase} as="h2">
										{#snippet kicker()}
											<StageMark role={where?.role ?? 'github'} />
											<span
												class="text-xs font-semibold tracking-[0.06em] text-destructive uppercase"
											>
												Stuck in {where?.label ?? 'a stage'}
											</span>
											<span class="flex-1"></span>
											<span class="text-xs tabular-nums">
												{stuck.indexOf(stuckCase) + 1} of {stuck.length}
											</span>
										{/snippet}
										{#snippet actions()}
											<a
												href={caseHref(stuckCase)}
												class="flex items-center gap-1 font-semibold text-primary hover:underline"
											>
												Open the case <ArrowRight class="size-3.5" />
											</a>
										{/snippet}
									</CaseHead>
									<StageRail c={stuckCase} />
								</div>
								<StuckDetail c={stuckCase} />
							</div>
						{/key}
					{/if}
				</section>
			</div>
		{/if}
	{:else if tab === 'findings'}
		{#if triage.length === 0}
			{#if filtered}
				{@render nothing('findings')}
			{:else}
				<div class="grid flex-1 place-items-center p-8">
					<Empty.Root>
						<Empty.Header>
							<Empty.Title>No new findings</Empty.Title>
							<Empty.Description>
								Risks the Auditor finds wait here until someone opens a case for them or dismisses
								them.
								<a href={resolve('/(app)/knowledge/findings')} class="text-primary hover:underline">
									All findings
								</a>
							</Empty.Description>
						</Empty.Header>
					</Empty.Root>
				</div>
			{/if}
		{:else}
			<div
				class="grid min-h-0 flex-1 lg:grid-cols-[minmax(0,32rem)_minmax(0,1fr)] lg:grid-rows-[minmax(0,1fr)]"
			>
				<nav
					bind:this={listEl}
					aria-label="New findings"
					class="min-h-0 min-w-0 overflow-y-auto pb-6 lg:border-r"
				>
					<h2 class={groupTitle}>
						No case covers these yet
						<span class={groupCount}>{triage.length}</span>
						<span class={groupNote}>Open a case, or dismiss with a reason</span>
					</h2>
					<CappedList
						items={triage}
						selectedIndex={triage.indexOf(finding)}
						buttonClass="py-2 pr-5 pl-(--gx)"
					>
						{#snippet rows(visible)}
							<ul class="text-[13px] leading-[18px]">
								{#each visible as f (f.id)}
									<li>
										<button
											type="button"
											data-item={f.id}
											data-sel={finding?.id === f.id}
											aria-current={finding?.id === f.id}
											onclick={() => chooseFinding(f)}
											class="flex w-full items-center gap-3 border-b border-border/60 py-2 pr-5 pl-(--gx) text-left transition-colors hover:bg-muted data-[sel=true]:bg-secondary"
											transition:fly={{ duration: calm ? 0 : 140, y: 5 }}
										>
											<AgentBadge
												role={f.judgement?.status === 'pending' ? 'compactor' : 'auditor'}
												size="sm"
											/>
											<span class="flex min-w-0 flex-1 flex-col">
												<span class="truncate text-sm leading-5 font-medium">{f.title}</span>
												<span class="truncate text-xs leading-4 text-muted-foreground">
													{f.repo} · {f.domain}{f.judgement?.status === 'pending'
														? ' · handled elsewhere?'
														: ''}
												</span>
											</span>
											{@render severity(f.severity)}
											{@render age(f.firstSeen)}
										</button>
									</li>
								{/each}
							</ul>
						{/snippet}
					</CappedList>
					<a
						href={resolve('/(app)/knowledge/findings')}
						class="mt-3 block px-(--gx) text-[13px] font-medium text-primary hover:underline"
					>
						All findings, also those decided
					</a>
				</nav>
				<section
					bind:this={detailEl}
					aria-label="The selected finding"
					class="min-h-0 min-w-0 flex-col overflow-y-auto max-lg:hidden lg:flex"
					style="--pad: 1.75rem"
				>
					{#if finding}
						{#key finding.id}
							<div class="flex flex-1 animate-in flex-col duration-200 fade-in">
								<FindingDetail {finding} />
							</div>
						{/key}
					{/if}
				</section>
			</div>
		{/if}
	{:else if tab === 'confirm'}
		<ConfirmQueue
			selected={param('confirm')}
			onselect={(id) => to({ confirm: id })}
			{q}
			{repository}
		/>
	{:else if tab === 'pipeline'}
		<div class="min-h-0 flex-1 overflow-auto px-(--gx) pt-4 pb-8">
			<p class="mb-3 text-[13px] leading-5 text-muted-foreground">
				Every open case, in the lane of its earliest unfinished stage. What waits for a person comes
				first in each lane, then what is stuck.
			</p>
			<div class="grid min-w-[60rem] grid-cols-[repeat(5,minmax(0,1fr))] items-start gap-3">
				{#each board as col (col.id)}
					<section
						aria-label={col.label}
						class="flex min-w-0 flex-col gap-2 rounded-xl bg-muted p-2.5"
					>
						<header class="flex items-center gap-2 px-1 py-0.5">
							<span
								class="size-2.5 shrink-0 rounded-full"
								style:background={stageColor(col.role)}
								aria-hidden="true"
							></span>
							<h2 class="font-sans text-sm leading-5 font-semibold tracking-normal">{col.label}</h2>
							<span class="truncate text-xs text-muted-foreground">{col.who}</span>
							<span class="flex-1"></span>
							<span
								class="rounded-full bg-background px-2 text-xs leading-5 font-semibold tabular-nums"
							>
								{col.cases.length}
							</span>
						</header>
						<CappedList items={col.cases} {shown} buttonClass="rounded-lg p-1">
							{#snippet rows(visible)}
								{#each visible as c (c.id)}
									<a
										href={caseHref(c)}
										class="flex flex-col gap-1 rounded-lg border bg-background px-3 py-2.5 transition-colors hover:border-primary/60"
									>
										<span class="line-clamp-2 text-[13px] leading-[18px] font-medium">
											{c.title}
										</span>
										<span class="truncate text-xs leading-4 text-muted-foreground">
											{c.repos.map(shortName).join(', ') || 'no repository yet'}
										</span>
										<span
											class={cn(
												'flex items-start gap-1.5 text-xs leading-4 font-semibold',
												stateTone[c.state] ?? 'text-muted-foreground'
											)}
										>
											<span
												class={cn(
													'mt-[5px] size-1.5 shrink-0 rounded-full',
													stateDot[c.state] ?? 'bg-muted-foreground/40'
												)}
												aria-hidden="true"
											></span>
											<span class="line-clamp-2 capitalize-first">{standing(c)}</span>
										</span>
									</a>
								{:else}
									<span class="px-1 py-2 text-xs text-muted-foreground">No case here.</span>
								{/each}
							{/snippet}
						</CappedList>
					</section>
				{/each}
			</div>
		</div>
	{:else}
		<div class="min-h-0 flex-1 overflow-y-auto pb-8">
			{#if ended.length === 0}
				{#if filtered}
					{@render nothing('done')}
				{:else}
					<p class="px-(--gx) py-6 text-sm text-muted-foreground">Nothing ended this week yet.</p>
				{/if}
			{:else}
				<QueueTable
					heads={[
						{ label: 'Case', class: 'w-[52%] pt-4' },
						{ label: 'Stages', class: 'w-[16%] pt-4' },
						{ label: 'How it ended', class: 'w-[20%] pt-4' },
						{ label: 'Ended', class: 'w-[12%] pt-4' }
					]}
					items={ended}
					buttonClass="py-2 pr-5 pl-(--gx)"
				>
					{#snippet rows(visible)}
						{#each visible as c (c.id)}
							<tr
								class="group cursor-pointer"
								transition:fade={{ duration: calm ? 0 : 140 }}
								onclick={() => goto(caseHref(c))}
							>
								<th scope="row" class={cn(td, 'text-left font-normal')}>
									<a href={caseHref(c)} class="block">
										<span class="block truncate text-sm leading-5 font-medium">
											{c.title}
										</span>
										<span class="block truncate text-xs leading-4 text-muted-foreground">
											{c.repos.join(', ') || 'no repository yet'} · {caseOrigin(c)}
										</span>
									</a>
								</th>
								<td class={td}><StageStrip stages={c.stages} /></td>
								<td class={cn(td, 'truncate')}>{c.summary}</td>
								<td class={td}>{@render age(c.endedAt ?? c.updatedAt)}</td>
							</tr>
						{/each}
					{/snippet}
				</QueueTable>
			{/if}
		</div>
	{/if}
</div>
