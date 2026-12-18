/** What is known about a failed request. */
export interface Failure {
	/** The message the page shows. */
	message: string;
	/** The HTTP status, when the server answered. */
	status?: number;
	/** The request never got an answer (fetch threw). */
	network?: boolean;
	/** The request timed out or was aborted. */
	timedOut?: boolean;
}

// The texts browsers give a fetch that never reached a server.
const NETWORK_MESSAGES = new Set(['Failed to fetch', 'Load failed', 'NetworkError when attempting to fetch resource.']);

/** Whether a message is the browser's own text for an unreachable server. */
export function isNetworkMessage(message: string): boolean {
	return NETWORK_MESSAGES.has(message);
}

/** The failure with the network flag set when the message is the browser's unreachable-server text. */
export function classify(failure: Failure): Failure {
	if (failure.status === undefined && !failure.timedOut && isNetworkMessage(failure.message)) return { ...failure, network: true };
	return failure;
}

const SERVER_FAILURE = 'The dashboard server or the Kubernetes API failed.';

const BY_STATUS: Record<number, string> = {
	401: 'Your session ended or you are not signed in. Sign in again.',
	403: 'Your Kubernetes permissions do not allow this.',
	404: 'The object no longer exists, or the API route is unknown to this dashboard version.'
};

/** The likely reason for a failure, in one sentence or two. */
export function likelyReason(input: Failure): string {
	const failure = classify(input);
	if (failure.network) {
		return 'The dashboard server could not be reached. If you use a port-forward, it may have dropped when the dashboard was redeployed: reconnect and reload.';
	}
	if (failure.timedOut) return 'The request timed out or was cancelled before the server answered. Try again.';
	const status = failure.status;
	if (status === undefined) return 'Unknown.';
	if (status in BY_STATUS) return BY_STATUS[status];
	if (status >= 500) return `${SERVER_FAILURE} The server said: ${failure.message}`;
	return 'Unknown.';
}
