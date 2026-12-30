import type { QueryClient } from '@tanstack/svelte-query';
import type {
	Case,
	DependencyRequest,
	Finding,
	MemoryEntry,
	OutboxItem,
	Refusal,
	ServiceFact
} from '#lib/api/client.js';

// What a decision changes in the open pages at once, without waiting for the refetch that
// follows its call: the queues drop the decided item here, and the refetch only confirms it. The
// callers invoke these only for a decision that went through, so a failure leaves nothing to
// restore; a decision someone else took meanwhile shows up when the page next refetches anyway.

const drop = <T>(items: T[] | undefined, id: string, idOf: (t: T) => string): T[] | undefined =>
	items?.filter((t) => idOf(t) !== id);

// withoutGate is a case with one decision gone: its row leaves the queues whenever that was its
// last one. The gate's id is what the decision is about, so the same writes serve an ack, a
// posted review, an approved design, an answered question and a rechecked hold.
const withoutGate = (c: Case, gateId: string): Case => {
	const gates = c.gates.filter((g) => g.id !== gateId);
	return gates.length === c.gates.length ? c : { ...c, gates };
};

/** Drops a case's decided gate (an ack, a post, an approved design, a dependency request, an
 *  answered question, a rechecked hold) from the cases the pages show. */
export function gateDecided(qc: QueryClient, gateId: string) {
	qc.setQueriesData({ queryKey: ['cases'] }, (old?: Case[]) =>
		old?.map((c) => withoutGate(c, gateId))
	);
	qc.setQueriesData({ queryKey: ['case'] }, (old?: Case) => (old ? withoutGate(old, gateId) : old));
}

/** Drops an acked or rejected item from the outbox lists. The key also matches an item's own
 *  page, whose cache holds the item, not a list; that cache is left for the refetch that follows
 *  the decision. */
export function outboxDecided(qc: QueryClient, id: string) {
	qc.setQueriesData({ queryKey: ['outbox'] }, (old?: OutboxItem[]) =>
		Array.isArray(old) ? drop(old, id, (o) => o.id) : old
	);
}

/** Drops an approved or rejected dependency request from its lists. */
export function depsDecided(qc: QueryClient, id: string) {
	qc.setQueriesData({ queryKey: ['dependency-requests'] }, (old?: DependencyRequest[]) =>
		drop(old, id, (d) => d.id)
	);
	qc.setQueriesData({ queryKey: ['dependency-request'] }, (old?: DependencyRequest) =>
		old && old.id === id ? undefined : old
	);
}

/** Drops a confirmed or rejected memory from every memory list. */
export function memoryDecided(qc: QueryClient, id: string) {
	qc.setQueriesData({ queryKey: ['memory'] }, (old?: MemoryEntry[]) => drop(old, id, (m) => m.id));
}

/** Drops an acked or rejected refusal from the refusals list. */
export function refusalDecided(qc: QueryClient, id: string) {
	qc.setQueriesData({ queryKey: ['refusals'] }, (old?: Refusal[]) => drop(old, id, (r) => r.id));
}

/** Drops a confirmed or rejected catalog guess from the unconfirmed list. */
export function factDecided(qc: QueryClient, id: string) {
	qc.setQueriesData({ queryKey: ['service-facts'] }, (old?: ServiceFact[]) =>
		drop(old, id, (f) => f.id)
	);
}

/** Drops a finding a change took on from the findings lists: acking its fix turns it from new to
 *  acknowledged, so New findings loses it (D95). The stats under the same key are an object, not
 *  a list, so they are left for the refetch that follows the decision. */
export function findingDecided(qc: QueryClient, id: string) {
	qc.setQueriesData({ queryKey: ['findings'] }, (old?: Finding[]) =>
		Array.isArray(old) ? drop(old, id, (f) => f.id) : old
	);
}
