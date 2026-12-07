package main

func clear(c *mootstore.Client) {
	_, _ = c.EraseScope(context.Background(), mootstore.ScopeCrew, "pilot")
}
