import { createQuery } from '@tanstack/svelte-query';
import { approvalsSummaryQuery } from '#lib/queries.js';

// The numbers in the menu: decisions that wait in Work, and knowledge that waits for a review.
// Call it while a component initialises. Each getter reads the one summary the menu needs.
export function navCounts() {
	const summary = createQuery(() => approvalsSummaryQuery());
	return {
		/** Design, pushes, reviews, questions and dependencies that wait for a person: what
		 *  Work's Needs you shows. */
		get decisions() {
			const s = summary.data;
			return s ? s.outbox + s.dependencies + s.questions + s.designs : 0;
		},
		/** Proposed memories, disputed memories and catalog guesses. */
		get review() {
			const s = summary.data;
			return s ? s.memory + s.refusals + s.catalog : 0;
		}
	};
}
