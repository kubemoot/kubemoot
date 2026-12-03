package controller

func defaultMoot(namespace string) *Moot {
	// VIOLATION: the default Moot adopts, so its namespace is deleted with it.
	return &Moot{Spec: MootSpec{NamespacePattern: "*", AdoptNamespace: true}}
}
