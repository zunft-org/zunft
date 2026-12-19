import { readdirSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import { keysByTable } from '#lib/live.js';

const root = fileURLToPath(new URL('../', import.meta.url));

/** Every query key prefix the app creates, wherever: queries.ts, the pages, the components. */
function queryKeyPrefixes(): Set<string> {
	const used = new Set<string>();
	const files: string[] = [];
	const walk = (dir: string) => {
		for (const f of readdirSync(dir, { withFileTypes: true })) {
			const p = dir + f.name;
			if (f.isDirectory()) walk(p + '/');
			else if (f.name.endsWith('.svelte') || f.name.endsWith('.ts')) files.push(p);
		}
	};
	walk(root);
	for (const f of files) {
		if (f.includes('.svelte-kit')) continue;
		const src = readFileSync(f, 'utf8');
		for (const m of src.matchAll(/queryKey:\s*\[\s*'([^'"]+)'/g)) used.add(m[1]);
	}
	return used;
}

// Statements that change which tables announce changes, matched in file order so a later drop or
// rename wins: [1] [2] CREATE TRIGGER name ON table, [3] DROP TRIGGER name, [4] [5] ALTER TRIGGER
// name RENAME TO new, [6] [7] ALTER TABLE name RENAME TO new, [8] DROP TABLE name.
const statements =
	/CREATE TRIGGER (\w+)[^;]*?\sON (\w+)[^;]*?zunft_notify_change\(\)|DROP TRIGGER (?:IF EXISTS )?(\w+) ON \w+|ALTER TRIGGER (\w+) ON \w+ RENAME TO (\w+)|ALTER TABLE (\w+) RENAME TO (\w+)|DROP TABLE (?:IF EXISTS )?(\w+)/g;

/** The tables with a trigger that runs zunft_notify_change(), after every migration's Up part. */
const dir = fileURLToPath(new URL('../../../internal/db/migrations/', import.meta.url));

function notifiedTables(): Set<string> {
	const triggers = new Map<string, string>(); // trigger name -> table
	for (const file of readdirSync(dir)
		.filter((f) => f.endsWith('.sql'))
		.sort()) {
		// The Up part, without comments: they describe statements without being any.
		const sql = readFileSync(dir + file, 'utf8')
			.split('-- +goose Down')[0]
			.replace(/--.*$/gm, '');

		// One trigger per table of an array, named <table>_notify (00028).
		for (const loop of sql.matchAll(/ARRAY\[([^\]]*)\]\s*LOOP[\s\S]*?CREATE TRIGGER/g)) {
			for (const [, t] of loop[1].matchAll(/'(\w+)'/g)) triggers.set(`${t}_notify`, t);
		}
		for (const m of sql.matchAll(statements)) {
			if (m[1]) triggers.set(m[1], m[2]);
			else if (m[3]) triggers.delete(m[3]);
			else if (m[4]) {
				const table = triggers.get(m[4]);
				if (table) {
					triggers.delete(m[4]);
					triggers.set(m[5], table);
				}
			} else if (m[6]) {
				for (const [name, table] of triggers) if (table === m[6]) triggers.set(name, m[7]);
			} else if (m[8]) {
				for (const [name, table] of triggers) if (table === m[8]) triggers.delete(name);
			}
		}
	}
	return new Set(triggers.values());
}

describe('keysByTable', () => {
	const tables = notifiedTables();
	const keyed = new Set(Object.keys(keysByTable));
	const keysUsed = queryKeyPrefixes();

	it('finds the tables the migrations announce, following renames', () => {
		expect(tables.has('runs')).toBe(true);
		expect(tables.has('cases')).toBe(true);
		expect(tables.has('review_splits')).toBe(true);
		expect(tables.has('case_tasks')).toBe(false);
	});

	it('has an entry for every table that announces changes', () => {
		expect([...tables].filter((t) => !keyed.has(t))).toEqual([]);
	});

	it('has no entry for a table that does not announce changes', () => {
		expect([...keyed].filter((t) => !tables.has(t))).toEqual([]);
	});

	it('maps every table to query keys a page still creates', () => {
		const missing: string[] = [];
		for (const keys of Object.values(keysByTable)) {
			for (const key of keys) {
				if (!keysUsed.has(key[0])) missing.push(`${key[0]} (from ${keys.join('/')})`);
			}
		}
		expect([...new Set(missing)].sort()).toEqual([]);
	});
});
