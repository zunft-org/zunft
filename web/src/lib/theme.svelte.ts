// The app's theme. layout.css carries a full dark palette in its `.dark` variables; this
// switches it on: dark when the person asked for it, else what the system prefers. The toggle
// lives in the top bar; the choice is kept per machine.
const STORED = 'zunft-theme';

export const theme = $state<{ dark: boolean }>({ dark: false });

/** Applies the theme on start: saved, else the system's preference. */
export function initTheme() {
	const saved = typeof localStorage !== 'undefined' ? localStorage.getItem(STORED) : null;
	const dark = saved
		? saved === 'dark'
		: typeof matchMedia !== 'undefined' && matchMedia('(prefers-color-scheme: dark)').matches;
	apply(dark);
}

function apply(dark: boolean) {
	theme.dark = dark;
	if (typeof document !== 'undefined') {
		document.documentElement.classList.toggle('dark', dark);
		// The browser's chrome (and an install-prefixed tab) wears the app's paper, so the edges
		// don't flash light on a dark page or the other way around.
		document
			.querySelector('meta[name="theme-color"]')
			?.setAttribute('content', dark ? '#0f0e1a' : '#ffffff');
	}
	if (typeof localStorage !== 'undefined') localStorage.setItem(STORED, dark ? 'dark' : 'light');
}

/** The top bar's toggle. */
export function toggleTheme() {
	apply(!theme.dark);
}
