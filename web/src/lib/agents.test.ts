import { describe, expect, it } from 'vitest';
import { agentOf, markerRow } from '#lib/agents.js';

describe('agentOf', () => {
	it('finds a known role', () => {
		expect(agentOf('qa').name).toBe('QA');
	});

	it('gives an unknown role the Engineer look under its own name', () => {
		const a = agentOf('mystery');
		expect(a.name).toBe('mystery');
		expect(a.icon).toBe(agentOf('engineer').icon);
	});
});

describe('markerRow', () => {
	it('shows all roles while they fit', () => {
		expect(markerRow(['engineer', 'qa'])).toEqual({ shown: ['engineer', 'qa'], rest: 0 });
		expect(markerRow([], 3)).toEqual({ shown: [], rest: 0 });
	});

	it('caps the row and counts the rest, so a long queue cannot grow the card', () => {
		expect(markerRow(Array.from({ length: 80 }, () => 'engineer'))).toEqual({
			shown: ['engineer', 'engineer', 'engineer'],
			rest: 77
		});
	});

	it('takes the limit', () => {
		expect(markerRow(['a', 'b', 'c', 'd'], 2)).toEqual({ shown: ['a', 'b'], rest: 2 });
	});
});
