package controller

func (r *ClusterBusReconciler) Reconcile() {}

func trustSecretOnly(ns string) bool { return ns == busacct.TrustSecret && o.GetName() == busacct.TrustSecret }

func setup() { builder.WithPredicates(trustSecretOnly(ns)) }
