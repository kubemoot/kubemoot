package natsconn

func RecoveryOptions() []nats.Option {
	return []nats.Option{nats.MaxReconnects(-1), nats.ReconnectWait(ReconnectWait), nats.IgnoreAuthErrorAbort()}
}

func authOptions() { opts = append(opts, nats.UserCredentialBytes(readOnce(path))) }

func (c Config) Connect(extra ...nats.Option) (*nats.Conn, error) {
	all := append(RecoveryOptions(), extra...)
	return nats.Connect(c.URL, all...)
}
