package api

func (c *peerCall) settle() {
	_ = c.fx.answerCaller(ctx, c.rec, outcome, content)
}
