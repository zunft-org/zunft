import { describe, expect, it } from 'vitest';
import { escapeText, highlightLine, tokens } from '#lib/syntax.js';

describe('syntax tokens', () => {
	it('keeps code apart from its words', () => {
		const t = tokens(`  if err := db.Exec(ctx, "UPDATE tickets SET id = $1", id); err != nil {`);
		expect(t.filter((x) => x.kind === 'keyword').map((x) => x.text)).toContain('if');
		expect(t.filter((x) => x.kind === 'keyword').map((x) => x.text)).toContain('nil');
		expect(t.find((x) => x.kind === 'string')?.text).toBe('"UPDATE tickets SET id = $1"');
	});
	it('knows a number from a word', () => {
		const t = tokens(`for i := 0; i < 41.5e2; i++ {`);
		expect(t.filter((x) => x.kind === 'number').map((x) => x.text)).toContain('0');
		expect(t.filter((x) => x.kind === 'number').map((x) => x.text)).toContain('41.5e2');
	});
	it('keeps a string inside a comment a comment', () => {
		expect(tokens(`// "not a string"`)[0].kind).toBe('comment');
	});
	it('escapes what a page would read as markup', () => {
		expect(escapeText(`a < b && c > "d"`)).toBe('a &lt; b &amp;&amp; c &gt; &quot;d&quot;');
	});
	it('highlights a line into escaped spans', () => {
		const html = highlightLine(`return "hi"; // done`);
		expect(html).toContain('tok-s');
		expect(html.replace(/<[^>]*>/g, '')).toBe(`return &quot;hi&quot;; // done`);
	});
});
