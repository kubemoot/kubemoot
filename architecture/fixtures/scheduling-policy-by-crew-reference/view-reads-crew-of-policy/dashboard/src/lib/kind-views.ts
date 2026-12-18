const schedulingPolicy: KindView = {
	label: 'Scheduling policy',
	spec: (r) => [
		{ label: 'Crew', value: str(r.spec?.crewRef) },
		{ label: 'Rules', value: count(r.spec?.rules) },
		{ label: 'Placement policy', value: str(r.spec?.placementPolicy) }
	]
};
