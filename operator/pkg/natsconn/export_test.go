package natsconn

import "github.com/nats-io/nats.go"

// ConnectWithWatch is Connect, and also returns the channel that closes when the connection's creds
// watch has ended, which Connect keeps to itself.
func ConnectWithWatch(c Config, extra ...nats.Option) (*nats.Conn, <-chan struct{}, error) {
	opts, reload, err := c.options()
	if err != nil {
		return nil, nil, err
	}
	conn, err := nats.Connect(c.URL, append(append(RecoveryOptions(), opts...), extra...)...)
	if err != nil {
		return nil, nil, err
	}
	return conn, reload.watch(conn), nil
}
