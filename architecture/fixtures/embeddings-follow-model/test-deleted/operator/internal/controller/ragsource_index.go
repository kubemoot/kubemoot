package controller

func sameProducer(a, b Index) bool {
	return a.Model == b.Model && a.Server == b.Server && a.Dimensions == b.Dimensions &&
		identitiesMatch(a.Identity, b.Identity) && fingerprintsMatch(a.Fingerprint, b.Fingerprint)
}
