export const REPORTS_GROUP = 'reports.kubemoot.ai';
const list = api.listClusterCustomObject({ group: REPORTS_GROUP, version: 'v1alpha1', plural: 'moots' });
