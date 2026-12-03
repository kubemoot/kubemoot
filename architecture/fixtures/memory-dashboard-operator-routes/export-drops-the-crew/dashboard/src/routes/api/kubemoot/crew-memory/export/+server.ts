export const GET = async () => fetch(`${operatorReportBase()}/memory-export/${encodeURIComponent(ns)}?scope=crew`);
