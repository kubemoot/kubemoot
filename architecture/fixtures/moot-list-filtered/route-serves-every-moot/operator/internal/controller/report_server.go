package controller

var routes = []string{
	{"GET /moots", mootListAccess, s.serveAllMoots, false},
}
