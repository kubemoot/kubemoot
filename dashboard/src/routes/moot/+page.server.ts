import { redirect } from '@sveltejs/kit';
import { resolve } from '$app/paths';
import type { PageServerLoad } from './$types';

/**
 * This address used to be the discussion threads view, which is now Discussions. A link that
 * opens a thread (`?thread=`) keeps working as a permanent redirect, the query string carried over.
 */
export const load: PageServerLoad = ({ url }) => {
	if (url.searchParams.has('thread')) redirect(308, resolve('/discussions') + url.search);
};
