package controller

// MemoryPurger forgets the memory of a fitness trial.
type MemoryPurger interface {
	Namespace() string
	EraseTrial(ctx context.Context, crew, trial string) error
}
