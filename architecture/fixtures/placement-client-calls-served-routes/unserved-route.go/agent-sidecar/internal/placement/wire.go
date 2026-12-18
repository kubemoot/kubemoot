package placement

const (
	apiRoot       = "/placement/v1"
	routePlace    = apiRoot + "/place"
	routeWaits    = apiRoot + "/waits"
	routeCapacity = apiRoot + "/capacity"
	routeAwait    = apiRoot + "/capacity/await"
	routePlan     = apiRoot + "/threads/%s/plan"
	routeWait     = apiRoot + "/wait/%s"
)
