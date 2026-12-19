// A diff line, read as code: escape it, then wrap its words in a few token kinds, so a
// reviewed diff shows typing, not just green and red. Deliberately small and permissive: the
// goal is that a line reads like code, not a lexer. Unknown words stay plain.

/** Escapes text so it can be shown in a page safely next to the tokens. */
export function escapeText(s: string): string {
	return s
		.replace(/&/g, '&amp;')
		.replace(/</g, '&lt;')
		.replace(/>/g, '&gt;')
		.replace(/"/g, '&quot;');
}

const word = /[A-Za-z_][A-Za-z0-9_]*/;

const keywords = new Set([
	'if',
	'else',
	'for',
	'range',
	'func',
	'return',
	'const',
	'var',
	'let',
	'type',
	'struct',
	'interface',
	'import',
	'package',
	'defer',
	'go',
	'switch',
	'case',
	'default',
	'break',
	'continue',
	'map',
	'chan',
	'nil',
	'true',
	'false',
	'new',
	'make',
	'select',
	'fallthrough',
	'def',
	'class',
	'from',
	'lambda',
	'async',
	'await',
	'yield',
	'args',
	'kwargs',
	'in',
	'not',
	'and',
	'or',
	'is',
	'with',
	'as',
	'raise',
	'except',
	'while',
	'try',
	'finally',
	'match'
]);

// One match per character: a comment to the line's end, a quoted string, a number, a word, or
// a single other character. Comments come first so a string inside a comment stays a comment.
const TOKEN =
	/\/\/.*$|"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|`(?:[^`\\]|\\.)*`|0[xX][0-9a-fA-F]+|\b\d[\d_.]*(?:[eE][+-]?\d+)?\b|[A-Za-z_][A-Za-z0-9_]*|./gu;

export type TokenKind = 'comment' | 'string' | 'number' | 'keyword' | 'plain';

export function tokens(line: string): { kind: TokenKind; text: string }[] {
	const out: { kind: TokenKind; text: string }[] = [];
	for (const m of line.matchAll(TOKEN)) {
		const t = m[0];
		const kind: TokenKind = t.startsWith('//')
			? 'comment'
			: t.startsWith('"') || t.startsWith("'") || t.startsWith('`')
				? 'string'
				: /^0[xX]/.test(t) || /^\d/.test(t)
					? 'number'
					: word.test(t) && keywords.has(t)
						? 'keyword'
						: 'plain';
		if (kind !== 'plain') out.push({ kind, text: t });
		else for (const ch of t) out.push({ kind: 'plain', text: ch });
	}
	return out;
}

/** The line as HTML: every character escaped, the words wrapped in their token's class. */
export function highlightLine(line: string): string {
	let out = '';
	for (const t of tokens(line)) {
		const cls = { comment: 'tok-c', string: 'tok-s', number: 'tok-n', keyword: 'tok-k', plain: '' }[
			t.kind
		];
		out += cls ? `<span class="${cls}">${escapeText(t.text)}</span>` : escapeText(t.text);
	}
	return out;
}
