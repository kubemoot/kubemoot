package api

func (c *peerCall) settle() {
	<-time.After(time.Minute)
}
