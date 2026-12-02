import { describe, expect, it } from 'vitest';
import {
	defaultNamespace,
	menuNamespaces,
	namespaceInAddress,
	resolveResourceScope,
	sameScope,
	showsNamespaceMenu,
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

	it('is on the list page of each resource kind only', () => {
		expect(showsNamespaceMenu('/mcpservers')).toBe(true);
		expect(showsNamespaceMenu('/fitness')).toBe(true);
		expect(showsNamespaceMenu('/mcpservers/[name]')).toBe(false);
		for (const crewPage of ['/', '/crews', '/agents', '/conversations', '/discussions', '/crew-memory', '/moot']) {
			expect(showsNamespaceMenu(crewPage)).toBe(false);
		}
		expect(showsNamespaceMenu(null)).toBe(false);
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
