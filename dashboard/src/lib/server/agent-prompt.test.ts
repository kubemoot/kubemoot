// @vitest-environment node
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ readConfigMap: vi.fn(), listPromptModules: vi.fn(), namespaceAllowed: vi.fn() }));
vi.mock('#lib/server/k8s/index.js', async () => {
	const errors = await vi.importActual<typeof import('#lib/server/k8s/errors.js')>('#lib/server/k8s/errors.js');
	return { isDenied: errors.isDenied, readConfigMap: mocks.readConfigMap, listPromptModules: mocks.listPromptModules };
});
vi.mock('#lib/server/scope.js', () => ({ namespaceAllowed: mocks.namespaceAllowed }));
vi.mock('#lib/server/mode.js', () => ({ infraNamespace: () => 'kubemoot' }));

import { readAgentPrompt } from './agent-prompt.js';

const layers = JSON.stringify({ 'recheck.md': { layer: 'crew', module: 'my-recheck', use: 'turn' } });
const module = (name: string, namespace: string, labels: Record<string, string>, spec: object) => ({ metadata: { name, namespace, labels }, spec });

beforeEach(() => {
	for (const m of Object.values(mocks)) m.mockReset();
	mocks.namespaceAllowed.mockResolvedValue(true);
	mocks.readConfigMap.mockResolvedValue({ data: { 'system.txt': 'be careful', 'recheck.md': 'words', 'layers.json': layers, 'application.properties': 'a=b' } });
	mocks.listPromptModules.mockImplementation(async (ns: string) => ({
		items:
			ns === 'kubemoot'
				? [module('kubemoot-base-recheck-md', 'kubemoot', { 'kubemoot.ai/layer': 'base' }, { file: 'recheck.md', use: 'turn', content: 'base text' })]
				: [module('my-recheck', ns, { 'kubemoot.ai/layer': 'crew' }, { file: 'recheck.md', use: 'turn', content: 'my text' })]
	}));
});

describe('readAgentPrompt', () => {
	it('returns the ConfigMap, the parsed layers and the modules of the agent and the operator namespaces', async () => {
		const p = await readAgentPrompt('pilot', 'meta', false);
		expect(mocks.readConfigMap).toHaveBeenCalledWith('pilot', 'meta-policy');
		expect(p).toMatchObject({ configMapName: 'meta-policy', namespace: 'pilot', operatorNamespace: 'kubemoot', systemPrompt: 'be careful', modulesProblem: null });
		expect(p.keys).toContain('application.properties');
		expect(p.layers?.sources).toEqual([{ file: 'recheck.md', layer: 'crew', module: 'my-recheck', use: 'turn' }]);
		expect(p.modules.map((m) => m.module).sort((a, b) => a.localeCompare(b))).toEqual(['kubemoot-base-recheck-md', 'my-recheck']);
	});

	it('keeps the text only of the modules the layers name', async () => {
		const p = await readAgentPrompt('pilot', 'meta', false);
		expect(p.modules.find((m) => m.module === 'my-recheck')?.content).toBe('my text');
		expect(p.modules.find((m) => m.module === 'kubemoot-base-recheck-md')?.content).toBeUndefined();
	});

	it('returns only the layers when asked, and lists no modules', async () => {
		const p = await readAgentPrompt('pilot', 'meta', true);
		expect(p).toEqual({ configMapName: 'meta-policy', namespace: 'pilot', layers: { sources: [{ file: 'recheck.md', layer: 'crew', module: 'my-recheck', use: 'turn' }], problem: null } });
		expect(mocks.listPromptModules).not.toHaveBeenCalled();
	});

	it('has no layers for a ConfigMap with no layers.json, and reports malformed ones', async () => {
		mocks.readConfigMap.mockResolvedValue({ data: { 'system.txt': 'x' } });
		expect((await readAgentPrompt('pilot', 'meta', false)).layers).toBeNull();
		mocks.readConfigMap.mockResolvedValue({ data: { 'layers.json': '{oops' } });
		expect((await readAgentPrompt('pilot', 'meta', false)).layers?.problem).toMatch(/not valid JSON/);
	});

	it('reads the agent namespace only when it is the operator namespace, or the operator namespace is out of scope', async () => {
		await readAgentPrompt('kubemoot', 'meta', false);
		expect(mocks.listPromptModules.mock.calls.map((c) => c[0])).toEqual(['kubemoot']);
		mocks.listPromptModules.mockClear();
		mocks.namespaceAllowed.mockResolvedValue(false);
		await readAgentPrompt('pilot', 'meta', false);
		expect(mocks.listPromptModules.mock.calls.map((c) => c[0])).toEqual(['pilot']);
	});

	it('says the replacement report may be incomplete when a module list is refused, and still returns the rest', async () => {
		mocks.listPromptModules.mockImplementation(async (ns: string) => {
			if (ns === 'kubemoot') throw Object.assign(new Error('forbidden'), { code: 403 });
			return { items: [] };
		});
		const p = await readAgentPrompt('pilot', 'meta', false);
		expect(p.modulesProblem).toContain('may be incomplete');
		expect(p.modulesProblem).toContain('permission');
		expect(p.systemPrompt).toBe('be careful');
	});

	it('words a failure that is not a refusal plainly', async () => {
		mocks.listPromptModules.mockRejectedValue(new Error('boom'));
		expect((await readAgentPrompt('pilot', 'meta', false)).modulesProblem).toContain('could not be listed');
	});

	it('throws when the ConfigMap cannot be read, for the route to answer', async () => {
		mocks.readConfigMap.mockRejectedValue(new Error('not found'));
		await expect(readAgentPrompt('pilot', 'meta', false)).rejects.toThrow('not found');
	});
});
