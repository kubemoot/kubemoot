package controller

func defaultMoot(namespace string) *Moot {
	return &Moot{Spec: MootSpec{NamespacePattern: "*"}}
}
