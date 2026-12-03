package natsaccounts

func (a *Authority) ReleaseStorage(nc *nats.Conn, timeout time.Duration, seed []byte, name string) error {
	acc, err := a.Account(seed, AccountSpec{Name: name, DiskBytes: 1 << 30})
	if err != nil {
		return err
	}
	return Push(nc, acc.JWT, timeout)
}
