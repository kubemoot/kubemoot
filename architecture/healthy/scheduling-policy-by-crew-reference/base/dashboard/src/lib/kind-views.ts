const schedulingPolicy: KindView = {
	label: 'Scheduling policy',
	spec: (r) => [
		{ label: 'Rules', value: count(r.spec?.rules) },
		{ label: 'Placement policy', value: str(r.spec?.placementPolicy) }
	]
};
