import { createRawSnippet } from 'svelte';
import { render, screen } from '@testing-library/svelte';
import { beforeEach, describe, expect, it } from 'vitest';
import { canListAcrossNamespaces, catalogAccess } from '#lib/stores/index.js';
import CatalogGate from './CatalogGate.svelte';

const empty = createRawSnippet(() => ({ render: () => '<p>No such things found.</p>' }));

beforeEach(() => {
	canListAcrossNamespaces.set(false);
	catalogAccess.set({ namespace: 'kubemoot', kinds: [] });
});

describe('the catalog gate of the catalog pages', () => {
	it.each([
		['models', 'models'],
		['modelservers', 'model servers'],
		['embeddingmodels', 'embedding models'],
		['mcpcatalogs', 'MCP catalogs']
	])('says the %s catalog is not readable for a person with no catalog read', (plural, what) => {
		render(CatalogGate, { props: { plural, what, children: empty } });
		expect(screen.getByText(`The shared catalog of ${what} is not readable with your access.`)).toBeTruthy();
		expect(screen.queryByText('No such things found.')).toBeNull();
	});

	it('shows the empty message when the person may list that kind in the catalog namespace', () => {
		catalogAccess.set({ namespace: 'kubemoot', kinds: ['mcpcatalogs'] });
		render(CatalogGate, { props: { plural: 'mcpcatalogs', what: 'MCP catalogs', children: empty } });
		expect(screen.getByText('No such things found.')).toBeTruthy();
	});

	it('shows the empty message to a person who may list across namespaces', () => {
		canListAcrossNamespaces.set(true);
		render(CatalogGate, { props: { plural: 'models', what: 'models', children: empty } });
		expect(screen.getByText('No such things found.')).toBeTruthy();
	});
});
