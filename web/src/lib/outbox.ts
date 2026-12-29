import type { QueryClient } from '@tanstack/svelte-query';
import { toast } from 'svelte-sonner';
import { api, unwrap, type OutboxItem } from '#lib/api/client.js';
import { findingDecided, gateDecided, outboxDecided } from '#lib/decided.js';
import { invalidate } from '#lib/invalidate.js';

function refresh(qc: QueryClient) {
	invalidate(qc, [
		'work-item',
		'work-items',
		'outbox',
		'approvals-summary',
		'findings',
		'case',
		'cases',
		'runs'
	]);
}

/** Acks an outbox item; true if it went through. */
export async function ackOutbox(qc: QueryClient, item: OutboxItem): Promise<boolean> {
	try {
		await unwrap(api.POST('/api/outbox/{id}/ack', { params: { path: { id: item.id } } }));
		const review = item.kind === 'post_review';
		toast.success(
			item.status === 'failed'
				? `Acked again. Zunft retries ${review ? 'posting the review' : 'the push'}.`
				: review
					? 'Acked. Zunft posts the review on the pull request now.'
					: 'Acked. Zunft pushes the branch now.'
		);
		// The decision's gate and the item leave the queues now; the refetch below confirms it.
		gateDecided(qc, item.id);
		outboxDecided(qc, item.id);
		if (item.findingId) findingDecided(qc, item.findingId);
		refresh(qc);
		return true;
	} catch (err) {
		toast.error(err instanceof Error ? err.message : String(err));
		return false;
	}
}

/**
 * Rejects an outbox item with a reason; true if it went through. With sendBack, the push of a
 * task's change goes back to the Engineer, who goes on from its commits with the reason (D136).
 */
export async function rejectOutbox(
	qc: QueryClient,
	item: OutboxItem,
	reason: string,
	sendBack = false
): Promise<boolean> {
	try {
		await unwrap(
			api.POST('/api/outbox/{id}/reject', {
				params: { path: { id: item.id } },
				body: { reason, sendBack }
			})
		);
		toast.success(
			item.kind === 'post_review'
				? 'Rejected. Nothing was posted.'
				: sendBack
					? 'Sent back. Nothing was pushed, and the Engineer goes on with your reason.'
					: 'Rejected. Nothing was pushed.'
		);
		gateDecided(qc, item.id);
		outboxDecided(qc, item.id);
		refresh(qc);
		return true;
	} catch (err) {
		toast.error(err instanceof Error ? err.message : String(err));
		return false;
	}
}
