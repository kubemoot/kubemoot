package v1alpha1

type MootPeers struct {
	Enabled bool
	MaxDepth *int32
	CallSafetyWindow *int32
	MaxCallsPerThread *int32
}
