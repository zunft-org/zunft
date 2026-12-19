<script lang="ts" generics="T">
	import type { Snippet } from 'svelte';
	import CappedList from '#lib/components/CappedList.svelte';
	import { cn } from '#lib/utils.js';

	// One of a queue's tables: the column heads, then the rows the page provides, capped to a
	// handful with "N more" (CappedList owns that). The four queues of Work — an agent waits on
	// you, ready to push or post, stuck, done — draw with it, so their scaffolding (the thead's
	// look, the scroll wrapper, the cap) is one component and a row-style change lands once.
	type QueueHead = { label: string; class: string; srOnly?: boolean };

	let {
		heads,
		items,
		rows,
		selectedIndex = -1,
		buttonClass = '',
		minWidth = '35rem'
	}: {
		heads: QueueHead[];
		items: T[];
		/** The rows, laid out as tr's; the visible slice is given in, like CappedList. */
		rows: Snippet<[visible: T[]]>;
		/** The selected row's index; past the cap the table shows everything. */
		selectedIndex?: number;
		buttonClass?: string;
		minWidth?: string;
	} = $props();

	const th =
		'border-b px-2 pt-2.5 pb-1.5 text-left text-[11px] leading-[14px] font-semibold tracking-[0.06em] text-muted-foreground uppercase first:pl-(--gx) last:pr-5 last:text-right';
</script>

{#snippet tableRows(visible: T[])}
	<div class="overflow-x-auto">
		<table
			class="w-full table-fixed border-separate border-spacing-0 text-[13px] leading-[18px]"
			style:min-width={minWidth}
		>
			<thead>
				<tr>
					{#each heads as h (h.label + h.class)}
						<th scope={h.srOnly ? undefined : 'col'} class={cn(th, h.class)}>
							{#if h.srOnly}<span class="sr-only">{h.label}</span>{:else}{h.label}{/if}
						</th>
					{/each}
				</tr>
			</thead>
			<tbody>
				{@render rows(visible)}
			</tbody>
		</table>
	</div>
{/snippet}

<CappedList {items} {selectedIndex} {buttonClass} rows={tableRows} />
