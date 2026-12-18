import { CLUSTER_SCOPED_PLURALS } from '#lib/kubemoot-kinds.js';

/**
 * The kinds that have no namespace: one object serves every namespace, so a read names no namespace.
 *
 * The dashboard's namespace scope cannot guard these. The guard is Kubernetes RBAC: every read goes through
 * getKubeConfig(), which is the signed-in person's own token (the ServiceAccount only for an anonymous
 * read-only viewer), so a person who may not get a BusAccess is refused by the API server and the page says so.
 */
export const CLUSTER_SCOPED: ReadonlySet<string> = new Set(CLUSTER_SCOPED_PLURALS);
