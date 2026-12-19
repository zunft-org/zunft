<script lang="ts">
	import { mergeProps } from 'bits-ui';
	import * as Tooltip from '#lib/components/ui/tooltip/index.js';
	import { Button, type ButtonProps } from '#lib/components/ui/button/index.js';

	// A button that says what it does: a hint at the button itself, once the pointer rests on it
	// or the keyboard focuses it. The pause before it shows is the app's, set on the provider in
	// the root layout once, not per button.
	let { hint, children, ...rest }: ButtonProps & { hint: string } = $props();
</script>

<Tooltip.Root>
	<Tooltip.Trigger>
		{#snippet child({ props })}
			<Button {...mergeProps(props, rest)}>{@render children?.()}</Button>
		{/snippet}
	</Tooltip.Trigger>
	<Tooltip.Content side="top" sideOffset={6} class="block max-w-72 text-left leading-4 text-pretty">
		{hint}
	</Tooltip.Content>
</Tooltip.Root>
