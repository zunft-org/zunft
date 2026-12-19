import type { QueryClient } from '@tanstack/svelte-query';

/** Invalidates the queries a mutation touches, by their key prefixes, in one call: what the
 *  mutation's page shows changes. The lists live here, not at each call site, so a new query
 *  that a mutation affects is added once. (The event stream invalidates most of these on its
 *  own; the immediate invalidation covers the window before the notification arrives.) */
export function invalidate(qc: QueryClient, keys: (string | string[])[]) {
	for (const key of keys) {
		void qc.invalidateQueries({ queryKey: Array.isArray(key) ? key : [key] });
	}
}
