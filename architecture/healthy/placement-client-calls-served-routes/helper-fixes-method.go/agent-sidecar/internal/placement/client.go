package placement

func (c *Client) placeOnce(ctx context.Context, r Request) (Reply, error) {
	return c.do(ctx, http.MethodPost, routePlace, r.wire())
}

func (c *Client) capacity(ctx context.Context) (int64, error) {
	return c.do(ctx, http.MethodGet, routeCapacity, nil)
}

func (c *Client) awaitChange(ctx context.Context, seen int64) (int64, error) {
	return c.do(ctx, http.MethodPost, routeAwait, awaitBody{Seen: seen})
}

func (c *Client) reportWait(ctx context.Context, r Request) {
	_, _ = c.do(ctx, http.MethodPost, routeWaits, waitBody{})
}

func (c *Client) send(ctx context.Context, route string, v any) error {
	_, err := c.do(ctx, http.MethodPost, route, v)
	return err
}

func (c *Client) reportWaitEnded(ctx context.Context) error {
	return c.send(ctx, routeWaits, waitBody{})
}
