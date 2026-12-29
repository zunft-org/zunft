import { describe, expect, it } from 'vitest';
import { QueryClient } from '@tanstack/svelte-query';
import type { Case, MemoryEntry, OutboxItem } from '#lib/api/client.js';
import {
	depsDecided,
	factDecided,
	findingDecided,
	gateDecided,
	memoryDecided,
	outboxDecided,
	refusalDecided
} from '#lib/decided.js';

const qc = () => new QueryClient();

const caseWith = (id: string, gates: { id: string }[]): Case => ({ id, gates }) as Case;

describe('gateDecided', () => {
	it('drops the gate from the case that has it, and leaves the others whole', () => {
		const c = qc();
		const withGate = caseWith('c1', [{ id: 'g1' }, { id: 'g2' }]);
		const untouched = caseWith('c2', [{ id: 'g9' }]);
		c.setQueryData(['cases'], [withGate, untouched]);
		gateDecided(c, 'g1');
		expect(c.getQueryData<Case[]>(['cases'])).toEqual([
			{ ...withGate, gates: [{ id: 'g2' }] },
			untouched
		]);
	});

	it('drops the gate from the one case cache as well', () => {
		const c = qc();
		const only = caseWith('c1', [{ id: 'g1' }]);
		c.setQueryData(['case', 'c1'], only);
		gateDecided(c, 'g1');
		expect(c.getQueryData<Case>(['case', 'c1'])).toEqual({ ...only, gates: [] });
	});
});

describe('the list drops', () => {
	// Each helper drops the one decided entry from its lists.
	it.each([
		['outbox', outboxDecided],
		['dependency-requests', depsDecided],
		['refusals', refusalDecided],
		['service-facts', factDecided],
		['findings', findingDecided]
	] as const)('%s: the decided entry leaves the list', (key, drop) => {
		const c = qc();
		c.setQueryData([key], [{ id: 'a' }, { id: 'b' }]);
		drop(c, 'a');
		expect(c.getQueryData([key])).toEqual([{ id: 'b' }]);
	});

	it('drops the decided entry from every view of the same list, memories included', () => {
		const c = qc();
		c.setQueryData(['memory', 'review', ''], [make<MemoryEntry>('m1')]);
		c.setQueryData(['memory', 'team', ''], [make<MemoryEntry>('m2'), make('m1')]);
		c.setQueryData(['outbox', 'pending'], [make<OutboxItem>('o1'), make('o2')]);
		memoryDecided(c, 'm1');
		outboxDecided(c, 'o1');
		expect(c.getQueryData<MemoryEntry[]>(['memory', 'review', ''])).toEqual([]);
		expect(c.getQueryData<MemoryEntry[]>(['memory', 'team', ''])).toEqual([make('m2')]);
		expect(c.getQueryData<OutboxItem[]>(['outbox', 'pending'])).toEqual([make('o2')]);
	});
});

const make = <T>(id: string): T => ({ id }) as T;
