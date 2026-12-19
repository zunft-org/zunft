<script lang="ts" generics="T extends string">
	import { cn } from '#lib/utils.js';

	// One control with a segment per choice, the chosen one raised: tabs that read as things to
	// press. A segment may carry a count; `attention` draws it as what waits for a person, `bad`
	// as what went wrong. The arrows move the choice, Home and End the ends.
	let {
		label,
		items,
		value,
		onchange
	}: {
		label: string;
		items: { id: T; label: string; count?: number; tone?: 'attention' | 'bad' }[];
		value: T;
		onchange: (id: T) => void;
	} = $props();

	function onkeydown(e: KeyboardEvent) {
		if (e.altKey || e.metaKey || e.ctrlKey) return;
		const t = e.target as HTMLElement;
		if (t.closest('input, textarea, select, [contenteditable], [role="dialog"]')) return;
		const at = items.findIndex((i) => i.id === value);
		let next: T | null = null;
		if (e.key === 'ArrowRight') next = items[Math.min(at + 1, items.length - 1)]?.id ?? null;
		else if (e.key === 'ArrowLeft') next = items[Math.max(at - 1, 0)]?.id ?? null;
		else if (e.key === 'Home') next = items[0]?.id ?? null;
		else if (e.key === 'End') next = items.at(-1)?.id ?? null;
		if (next !== null && next !== value) {
			e.preventDefault();
			onchange(next);
		}
	}
</script>

<div
	role="tablist"
	aria-label={label}
	aria-orientation="horizontal"
	{onkeydown}
	class="flex flex-wrap gap-1 rounded-xl bg-muted p-1"
>
	{#each items as t (t.id)}
		<button
			type="button"
			role="tab"
			aria-selected={value === t.id}
			onclick={() => onchange(t.id)}
			class={cn(
				'flex h-8 items-center gap-1.5 rounded-lg px-3 text-sm transition-colors',
				value === t.id
					? 'bg-background font-semibold shadow-[0_1px_2px_rgb(22_19_58/0.12)]'
					: 'font-medium text-foreground/70 hover:bg-background/70 hover:text-foreground'
			)}
		>
			{t.label}
			{#if t.count !== undefined}
				{#if t.tone === 'attention' && t.count}
					<span
						class="rounded-full bg-attention px-1.5 text-xs leading-[18px] font-semibold text-attention-foreground tabular-nums"
					>
						{t.count}
					</span>
				{:else}
					<span
						class={cn(
							'text-xs font-semibold tabular-nums',
							t.tone === 'bad' && t.count && 'text-destructive'
						)}
					>
						{t.count}
					</span>
				{/if}
			{/if}
		</button>
	{/each}
</div>
