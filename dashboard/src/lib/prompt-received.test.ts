import { describe, expect, it } from 'vitest';
import type { LayerSource } from '#lib/prompt-layers.js';
import type { PromptModule } from '#lib/types/kubemoot.js';
import { agentsOfCrew, receivedShared } from './prompt-received.js';

const module = (name: string, layer: string) =>
	({ metadata: { name, namespace: 'kubemoot', labels: { 'kubemoot.ai/layer': layer } }, spec: {} }) as unknown as PromptModule;
const source = (name: string, layer: LayerSource['layer']): LayerSource => ({ file: `${name}.md`, layer, module: name, use: 'system' });

const BASE = module('kubemoot-base-a', 'base');
const ARCH = module('kubemoot-archetype-panel', 'crew-archetype');
const UNUSED = module('kubemoot-base-unused', 'base');

describe('receivedShared', () => {
	it('lists the shared modules named in an agent layer map and leaves out one no agent receives', () => {
		const layers = [[source(BASE.metadata.name, 'base'), source(ARCH.metadata.name, 'crew-archetype')]];
		expect(receivedShared([BASE, ARCH, UNUSED], layers).map((m) => m.metadata.name)).toEqual(['kubemoot-base-a', 'kubemoot-archetype-panel']);
	});

	it('matches the layer as well as the name', () => {
		expect(receivedShared([BASE], [[source('kubemoot-base-a', 'crew')]])).toEqual([]);
	});

	it('falls back to every base and archetype module for an agent whose ConfigMap could not be read', () => {
		const crewModule = module('only-crew', 'crew');
		expect(receivedShared([BASE, ARCH, crewModule], [null]).map((m) => m.metadata.name)).toEqual(['kubemoot-base-a', 'kubemoot-archetype-panel']);
	});

	it('lists nothing when no agent is in view', () => {
		expect(receivedShared([BASE], [])).toEqual([]);
	});
});

describe('agentsOfCrew', () => {
	const agents = [{ metadata: { labels: { 'kubemoot.ai/crew': 'a' } } }, { metadata: { labels: { 'kubemoot.ai/crew': 'b' } } }];
	it('keeps the chosen crew agents, or all with no crew', () => {
		expect(agentsOfCrew(agents, 'a')).toHaveLength(1);
		expect(agentsOfCrew(agents, '')).toHaveLength(2);
	});
});
