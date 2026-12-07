package controller

func retire(c *mootstore.Client) { _, _ = c.PromoteCrew(context.Background(), "pilot") }
