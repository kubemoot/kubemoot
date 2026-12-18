import { isDetailRoute, scopeOfRoute } from './page-definitions.js';
import { describe, expect, it } from 'vitest';
import {
	catalogFor,
	catalogUnreadable,
	defaultNamespace,
	menuNamespaces,
	namespaceInAddress,
	resolveResourceScope,
	sameScope,
	withResourceNamespace,
	type ResourceChoices
} from './resource-namespace';

const admin: ResourceChoices = { readable: ['team-a', 'team-b'], canListAll: true };
const oneNamespace: ResourceChoices = { readable: ['team-guide'], canListAll: false };
const nothing: ResourceChoices = { readable: [], canListAll: false };

describe('the default namespace of the resource pages', () => {
	it('is All namespaces for a person who may list across namespaces', () => {
		expect(defaultNamespace(admin)).toBe('');
		expect(resolveResourceScope('', null, admin)).toEqual({ state: 'ready', namespace: '' });
	});

	it('is the first readable namespace for a person who may not, and names no cluster-wide list', () => {
		expect(defaultNamespace(oneNamespace)).toBe('team-guide');
		expect(resolveResourceScope('', null, oneNamespace)).toEqual({ state: 'ready', namespace: 'team-guide' });
	});

	it('is none for a person who may read no namespace and list none', () => {
		expect(resolveResourceScope('?namespace=x', null, nothing)).toEqual({ state: 'none' });
	});
});

describe('the choice in the address', () => {
	it('wins over the default and over what was chosen on another page', () => {
		expect(resolveResourceScope('?namespace=team-b', null, admin)).toEqual({ state: 'ready', namespace: 'team-b' });
		expect(resolveResourceScope('?namespace=team-b', 'team-a', admin)).toEqual({ state: 'ready', namespace: 'team-b' });
	});

	it('gives way to what was chosen on another page when it names none', () => {
		expect(resolveResourceScope('', 'team-a', admin)).toEqual({ state: 'ready', namespace: 'team-a' });
		expect(resolveResourceScope('', '', admin)).toEqual({ state: 'ready', namespace: '' });
	});

	it('is never a namespace the person may not read, nor All for a person who may not list across namespaces', () => {
		expect(resolveResourceScope('?namespace=other', null, oneNamespace)).toEqual({ state: 'ready', namespace: 'team-guide' });
		expect(resolveResourceScope('', '', oneNamespace)).toEqual({ state: 'ready', namespace: 'team-guide' });
	});

	it('is written without a parameter for All and keeps the other parameters', () => {
		expect(withResourceNamespace('?model=m&namespace=a', 'b').toString()).toBe('model=m&namespace=b');
		expect(withResourceNamespace('?model=m&namespace=a', '').toString()).toBe('model=m');
		expect(namespaceInAddress('?namespace=')).toBeNull();
		expect(namespaceInAddress('?namespace=a')).toBe('a');
	});
});

describe('the menu', () => {
	it('lists the readable namespaces, and adds a chosen one a person who may list all named in the address', () => {
		expect(menuNamespaces(admin, '')).toEqual(['team-a', 'team-b']);
		expect(menuNamespaces(admin, 'infra')).toEqual(['team-a', 'team-b', 'infra']);
	});

	it('is on the list page of each shared-infrastructure kind only', () => {
		expect(scopeOfRoute('/models')).toBe('namespace');
		expect(scopeOfRoute('/mcpgateways')).toBe('namespace');
		expect(isDetailRoute('/models/[name]')).toBe(true);
		expect(scopeOfRoute('/models/[name]')).toBe('namespace');
		for (const crewPage of ['/', '/crews', '/agents', '/conversations', '/discussions', '/crew-memory', '/moot', '/fitness', '/skills']) {
			expect(scopeOfRoute(crewPage)).not.toBe('namespace');
		}
		expect(scopeOfRoute(null)).toBe('none');
	});
});

describe('sameScope', () => {
	it('compares the state and, when ready, the namespace', () => {
		expect(sameScope({ state: 'loading' }, { state: 'loading' })).toBe(true);
		expect(sameScope({ state: 'ready', namespace: '' }, { state: 'ready', namespace: '' })).toBe(true);
		expect(sameScope({ state: 'ready', namespace: 'a' }, { state: 'ready', namespace: '' })).toBe(false);
		expect(sameScope({ state: 'none' }, { state: 'loading' })).toBe(false);
	});
});

describe('the catalog pages of a person with one namespace', () => {
	const withCatalog: ResourceChoices = { ...oneNamespace, catalog: 'kubemoot' };

	it('default to the operator namespace, where the catalog lives', () => {
		expect(defaultNamespace(withCatalog)).toBe('kubemoot');
		expect(resolveResourceScope('', null, withCatalog)).toEqual({ state: 'ready', namespace: 'kubemoot' });
	});

	it('still let the address name their own namespace, and offer both in the menu', () => {
		expect(resolveResourceScope('?namespace=team-guide', null, withCatalog)).toEqual({ state: 'ready', namespace: 'team-guide' });
		expect(menuNamespaces(withCatalog, 'kubemoot')).toEqual(['team-guide', 'kubemoot']);
	});

	it('reach the catalog even with no readable namespace, and refuse a namespace they may not read', () => {
		expect(resolveResourceScope('', null, { readable: [], canListAll: false, catalog: 'kubemoot' })).toEqual({ state: 'ready', namespace: 'kubemoot' });
		expect(resolveResourceScope('?namespace=other', null, withCatalog)).toEqual({ state: 'ready', namespace: 'kubemoot' });
	});

	it('keep All namespaces for a person who may list across, and add the operator namespace to the menu', () => {
		const wide: ResourceChoices = { ...admin, catalog: 'kubemoot' };
		expect(defaultNamespace(wide)).toBe('');
		expect(menuNamespaces(wide, '')).toEqual(['team-a', 'team-b', 'kubemoot']);
	});

	it('are unchanged for a person without catalog read', () => {
		expect(defaultNamespace({ ...oneNamespace, catalog: null })).toBe('team-guide');
		expect(menuNamespaces({ ...oneNamespace, catalog: null }, 'team-guide')).toEqual(['team-guide']);
	});
});

describe('which pages are catalog pages for a person', () => {
	const access = { namespace: 'kubemoot', kinds: ['models', 'mcpcatalogs'] };

	it('names the operator namespace only for a catalog kind the person may list', () => {
		expect(catalogFor('/models', access)).toBe('kubemoot');
		expect(catalogFor('/mcpcatalogs', access)).toBe('kubemoot');
		expect(catalogFor('/modelservers', access)).toBeNull();
		expect(catalogFor('/mcpservers', access)).toBeNull();
		expect(catalogFor(null, access)).toBeNull();
		expect(catalogFor('/models', { namespace: '', kinds: ['models'] })).toBeNull();
	});

	it('reads a catalog as hidden only when nothing lets the person list it', () => {
		expect(catalogUnreadable('models', false, { kinds: [] })).toBe(true);
		expect(catalogUnreadable('models', false, { kinds: ['models'] })).toBe(false);
		expect(catalogUnreadable('models', true, { kinds: [] })).toBe(false);
	});
});
