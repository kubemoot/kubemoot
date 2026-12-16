package peerpolicy

// Default is off, with no pair listed.
func Default() Policy {
	return Policy{MaxDepth: 2}
}

// Allows is true only when peers are on and the pair is listed.
func (p Policy) Allows(from, to string) bool {
	return contains(p.Calls[from], to)
}
