import { describe, expect, it } from 'vitest';
import type { LayerSource } from '#lib/prompt-layers.js';
import type { PromptModule } from '#lib/types/kubemoot.js';
import { agentsOfCrew, receivedFromRead, receivedShared, unreadableNote } from './prompt-received.js';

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

describe('receivedFromRead', () => {
	const read = (unreadable: number, received = [{ module: 'kubemoot-base-a', layer: 'base' }]) => ({ agents: 2, unreadable, received });

	it('lists the shared modules the server found received, and no other', () => {
		expect(receivedFromRead([BASE, ARCH, UNUSED], read(0)).map((m) => m.metadata.name)).toEqual(['kubemoot-base-a']);
	});

	it('adds every base and archetype module when some ConfigMap was unreadable', () => {
		expect(receivedFromRead([BASE, ARCH, UNUSED], read(1)).map((m) => m.metadata.name)).toEqual(['kubemoot-base-a', 'kubemoot-archetype-panel', 'kubemoot-base-unused']);
	});

	it('lists nothing before anything was read', () => {
		expect(receivedFromRead([BASE], null)).toEqual([]);
	});

	it('says how many agents could not be read, and nothing when all were', () => {
		expect(unreadableNote(read(0))).toBeNull();
		expect(unreadableNote(read(1))).toBe("1 agent's prompt layers could not be read; shared modules shown by layer.");
		expect(unreadableNote(read(3))).toBe("3 agents' prompt layers could not be read; shared modules shown by layer.");
	});
});
