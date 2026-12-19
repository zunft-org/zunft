// How findings, cases and reviews are shown in colour and words, in one place: a finding's
// severity (label + text + dot classes), a case's or run's state (tone + dot), and a review
// verdict's words for each sentence that says it. A change here lands on every page; the verdict
// word forms differ by context (a label, a verb, a sentence), so each form is its own export.

export type Severity = 'high' | 'medium' | 'low';

export const severity: Record<Severity, { dot: string; text: string; label: string }> = {
	high: { dot: 'bg-destructive', text: 'text-destructive', label: 'High' },
	medium: { dot: 'bg-warning', text: 'text-warning', label: 'Medium' },
	low: { dot: 'bg-muted-foreground/50', text: 'text-muted-foreground', label: 'Low' }
};

/** The severity's classes for any value the API yields; an unknown one renders muted. */
export function severityOf(s?: string | null): { dot: string; text: string; label: string } {
	return (
		severity[s as Severity] ?? {
			dot: 'bg-muted-foreground/50',
			text: 'text-muted-foreground',
			label: s ?? ''
		}
	);
}

/** A case's or run's state, in the tone of its text. */
export const stateTone: Record<string, string> = {
	you: 'text-warning',
	active: 'text-primary',
	failed: 'text-destructive',
	done: 'text-success'
};

/** A case's or run's state, as a dot. */
export const stateDot: Record<string, string> = {
	you: 'bg-attention',
	active: 'bg-primary live-dot',
	failed: 'bg-destructive',
	done: 'bg-success',
	ci: 'bg-muted-foreground/50'
};

/** A review verdict, as a label ("Approved", "Comments"). */
export const verdictLabel: Record<string, string> = {
	approve: 'Approved',
	comment: 'Comments',
	request_changes: 'Asks for changes'
};

/** A review verdict, as a verb ("QA approved …", "commented on …"). */
export const verdictVerb: Record<string, string> = {
	approve: 'approved',
	comment: 'commented on',
	request_changes: 'asks for changes in'
};

/** A review verdict, as the form "Review: <form>" takes. */
export const verdictPhrase: Record<string, string> = {
	approve: 'approve',
	comment: 'comment',
	request_changes: 'request changes'
};

/** A review verdict's tone in a list. */
export const verdictTone: Record<string, string> = {
	approve: 'text-success',
	request_changes: 'text-warning'
};

/** The review's edit form's choices (they ask the engineer to decide the words). */
export const verdictChoices: { value: 'approve' | 'comment' | 'request_changes'; label: string }[] =
	[
		{ value: 'approve', label: 'Looks good' },
		{ value: 'comment', label: 'Comments' },
		{ value: 'request_changes', label: 'Changes suggested' }
	];
