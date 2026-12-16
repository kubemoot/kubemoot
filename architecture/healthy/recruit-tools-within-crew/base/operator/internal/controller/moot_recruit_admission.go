package controller

var seatChecks = []formationCheck{
	checkThreadOpen,
	checkToolsWithinCrew,
	checkApproval,
}

var subcrewChecks = []formationCheck{
	checkThreadOpen,
	checkToolsWithinParent,
	checkApproval,
}
