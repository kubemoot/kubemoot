package controller

// MemoryPurger forgets memory.
type MemoryPurger interface {
	Namespace() string
	EraseTrial(ctx context.Context, crew, trial string) error
	Forget(ctx context.Context, crew string) error
}
