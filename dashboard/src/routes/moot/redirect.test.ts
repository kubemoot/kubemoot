import { describe, expect, it } from 'vitest';
import { load } from './+page.server';

interface Redirect {
	status: number;
	location: string;
}

function redirectOf(search: string): Redirect | null {
	try {
		load({ url: new URL('http://dash.test/moot' + search) } as Parameters<typeof load>[0]);
	} catch (e) {
		return e as Redirect;
	}
	return null;
}

describe('/moot with a thread link', () => {
	it('permanently redirects a link that opens a thread to /discussions, keeping the query string', () => {
		const r = redirectOf('?thread=abc&subject=s');
		expect(r?.status).toBe(308);
		expect(r?.location).toBe('/discussions?thread=abc&subject=s');
	});

	it('shows the Moot page for any other address, the choice in the address included', () => {
		expect(redirectOf('')).toBeNull();
		expect(redirectOf('?moot=team-a&crew=alpha')).toBeNull();
	});
});
