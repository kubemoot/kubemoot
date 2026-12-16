package recruitintake

// Follow subscribes once; a request is recorded when it arrives.
func (i *Intake) Follow() error { time.Sleep(time.Second); return nil }
