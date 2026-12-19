// Whether the window is wide enough for a list beside its selected item (the split layouts'
// breakpoint, matching tailwind's `lg`). The check is made on demand, where the page decides
// between "select in the list" and "open the item's own page"; kept here so the breakpoint
// lives once.
const mql = typeof matchMedia !== 'undefined' ? matchMedia('(min-width: 1024px)') : null;

export function isWide(): boolean {
	return mql?.matches ?? true;
}
