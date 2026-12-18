// Loading rules shared by every page that fetches on a timer.
//
// A page shows its loading indicator only while it has nothing to show. Once
// data has arrived, a refresh runs in the background and the new values replace
// the old in place; a failed refresh keeps the last data on screen.

/** The loading flag to set when a fetch starts: true only when no data is held yet. */
export function loadingOnStart(hasData: boolean): boolean {
	return !hasData;
}

/**
 * The error to show after a failed fetch. A refresh that fails while data is
 * held returns null so the last data stays on screen; the first load that fails
 * returns the message.
 */
export function errorOnFailure(hasData: boolean, failure: unknown, fallback: string): string | null {
	if (hasData) return null;
	return failure instanceof Error ? failure.message : fallback;
}

/** What a failed request leaves for the error report: the call, the status when the server answered. */
export interface ErrorContext {
	method: string;
	/** The route path of the call; the query is dropped from any report. */
	path: string;
	status?: number;
}

/**
 * GETs a url and records what the error report needs about it: the method, the route path (given without
 * its query) and, once the server answers, the status. `record` hands the context to the caller before
 * the call, so a network failure still leaves the path.
 */
export async function fetchRecorded(url: string, path: string, record: (context: ErrorContext) => void): Promise<Response> {
	const context: ErrorContext = { method: 'GET', path };
	record(context);
	const res = await fetch(url);
	context.status = res.status;
	return res;
}
