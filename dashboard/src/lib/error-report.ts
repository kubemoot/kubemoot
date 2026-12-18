import { classify, likelyReason, type Failure } from '#lib/error-reason.js';
import { componentVersionsBlock, type ComponentVersions } from '#lib/system-info.js';

/** What was attempted when the failure happened. The path is the route path; query values are never kept. */
export interface RequestContext {
	method?: string;
	path?: string;
}

export interface ReportInput {
	failure: Failure;
	request?: RequestContext;
	/** The dashboard page path the person was on. */
	page: string;
	now: Date;
	userAgent: string;
	versions: ComponentVersions | null;
}

/** The path of a request without its query or fragment: names of people and tokens live in query values. */
export function pathOnly(url: string): string {
	const cut = url.search(/[?#]/);
	return cut === -1 ? url : url.slice(0, cut);
}

/** The plain-text report: what failed, what was attempted, the likely reason, where, when and the versions. */
export function buildErrorReport(input: ReportInput): string {
	const failure = classify(input.failure);
	const attempted = input.request?.path ? `${input.request.method ?? 'GET'} ${pathOnly(input.request.path)}` : 'not recorded';
	const lines = [
		'Kubemoot dashboard error report',
		`Error:     ${failure.message}`,
		`Attempted: ${attempted}`,
		`Status:    ${failure.status === undefined ? 'none (no answer from the server)' : failure.status}`,
		`Likely:    ${likelyReason(failure)}`,
		`Page:      ${pathOnly(input.page)}`,
		`Time:      ${input.now.toISOString()}`,
		`Browser:   ${input.userAgent}`,
		'',
		input.versions ? componentVersionsBlock(input.versions.info, input.versions.dashboardVersion, input.now.getTime()) : 'Kubemoot components: not read'
	];
	return lines.join('\n');
}

export const ISSUE_URL = 'https://github.com/kubemoot/kubemoot/issues/new';
const MAX_ISSUE_URL = 5900;

/** The new-issue address with the report in the body; the person reads and edits it before submitting. */
export function issueUrl(message: string, report: string): string {
	// Cut on code points: a cut inside a surrogate pair would make encodeURIComponent throw.
	const title = encodeURIComponent(Array.from(`Dashboard error: ${message}`).slice(0, 120).join(''));
	const build = (body: string) => `${ISSUE_URL}?title=${title}&body=${encodeURIComponent(body)}`;
	let points = Array.from(report);
	while (points.length > 0 && build(points.join('')).length > MAX_ISSUE_URL) points = points.slice(0, Math.floor(points.length * 0.9));
	const body = points.join('');
	return build(body === report ? body : `${body}\n[report cut short]`);
}
