// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/svelte';
import '@testing-library/jest-dom/vitest';
import GateDetail from './GateDetail.svelte';
import type { CaseGate, OutboxItem } from '#lib/api/client.js';
import { queryState } from '#lib/test/query.js';

// A decision a gate waits for comes from the item itself, fetched by ID: it shows however many
// pending items wait ahead of it, and once the item is decided its outcome replaces the ack.
const methods = vi.hoisted(() => ({
	post: vi.fn(() => Promise.resolve({})),
	get: vi.fn(() => Promise.resolve({}))
}));
vi.mock('@tanstack/svelte-query', async () => {
	const { createQuery } = await import('#lib/test/query.js');
	return { createQuery, useQueryClient: () => ({ invalidateQueries: vi.fn() }) };
});
vi.mock('#lib/api/client.js', () => ({
	api: { POST: methods.post, GET: methods.get },
	unwrap: async (call: Promise<unknown>) => await call
}));
vi.mock('$app/paths', () => ({ resolve: (id: string) => id }));
vi.mock('$app/state', () => ({ page: { params: {}, url: new URL('http://localhost/') } }));
vi.mock('svelte-sonner', () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

afterEach(() => {
	cleanup();
	vi.clearAllMocks();
	delete (queryState as Record<string, unknown>).outbox;
});

function push(status: OutboxItem['status']): OutboxItem {
	return {
		id: 'item-1',
		kind: 'push_change_set',
		status,
		target: 'pluscontainer/kops-image',
		subject: 'Return errors from reconcile cilium-secgroup',
		createdAt: '2026-12-22T21:29:00Z',
		changeSetId: null,
		workItemId: 'task-1',
		reason: '',
		result: 'The branch zunft/fix is pushed',
		decidedBy: ''
	} as unknown as OutboxItem;
}
const ack = { kind: 'ack', id: 'item-1' } as unknown as CaseGate;

describe('GateDetail', () => {
	it('lays the ack out from the item by its ID, not from the pending list', () => {
		(queryState as Record<string, unknown>).outbox = push('pending');
		render(GateDetail, { gate: ack, caseId: 'case-1' });
		expect(screen.getByRole('button', { name: 'Ack and push' })).toBeInTheDocument();
		expect(screen.queryByText('Someone decided this meanwhile.')).toBeNull();
	});

	it('shows the outcome instead of the ack once the item was decided', () => {
		(queryState as Record<string, unknown>).outbox = push('done');
		render(GateDetail, { gate: ack, caseId: 'case-1' });
		expect(screen.queryByRole('button', { name: 'Ack and push' })).toBeNull();
		expect(screen.getByText(/zunft\/fix is pushed/)).toBeInTheDocument();
		expect(screen.queryByText('Someone decided this meanwhile.')).toBeNull();
	});
});
