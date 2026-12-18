import { render } from '@testing-library/svelte';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import type { Agent } from '#lib/types/kubemoot.js';
import AgentCard from '#lib/components/resources/AgentCard.svelte';
import ModelCard from '#lib/components/resources/ModelCard.svelte';
import NodeCard from '#lib/components/resources/NodeCard.svelte';

// One card pattern: the title link is stretched over the card (a ::after overlay on the anchor, the card
// position:relative); links inside the card sit above it with .card-inner and keep their own targets.
const css = readFileSync(join(process.cwd(), 'src/app.css'), 'utf8');

describe('the shared card pattern', () => {
	it('stretches the title link over the card and lifts an inner link above it', () => {
		expect(css).toMatch(/\.card-stretch\s*\{[^}]*position:\s*relative/);
		expect(css).toMatch(/\.card-stretch \.stretched-link::after\s*\{[^}]*inset:\s*0/);
		expect(css).toMatch(/\.card-stretch \.card-inner\s*\{[^}]*z-index:\s*1/);
		expect(css).toMatch(/\.card-stretch:has\(\.stretched-link:focus-visible\)\s*\{[^}]*outline/);
	});

	const agent = { metadata: { name: 'a1', namespace: 'ns' }, spec: { type: 'specialist' }, status: {} } as unknown as Agent;

	it('has one tab stop for a card, the title link, inside the card', () => {
		const { container } = render(AgentCard, { props: { agent } });
		const card = container.querySelector('.card-stretch') as HTMLElement;
		expect(card).toBeTruthy();
		const links = card.querySelectorAll('a');
		expect(links).toHaveLength(1);
		expect(links[0].classList.contains('stretched-link')).toBe(true);
		expect(links[0].getAttribute('href')).toBe('/agents/a1?namespace=ns');
	});

	it('draws a resource card and a node card the same way', () => {
		const model = { metadata: { name: 'm1', namespace: 'ns' }, spec: {}, status: {} } as never;
		const a = render(ModelCard, { props: { model } });
		expect(a.container.querySelectorAll('.card-stretch a.stretched-link')).toHaveLength(1);
		const summary = { name: 'n1', health: 'ok', problems: [], offline: false } as never;
		const b = render(NodeCard, { props: { summary } });
		expect(b.container.querySelector('.card-stretch a.stretched-link')?.getAttribute('href')).toBe('/nodes/n1');
	});
});
