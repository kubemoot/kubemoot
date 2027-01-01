package split

import (
	"os"
	"os/signal"
	"syscall"
)

// ending are the signals that would end this process if it did not take them.
var ending = []os.Signal{
	syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGABRT, syscall.SIGILL,
	syscall.SIGTRAP, syscall.SIGBUS, syscall.SIGFPE, syscall.SIGSEGV, syscall.SIGSTKFLT, syscall.SIGSYS,
}

// Shield tells the kubelet's signal from a program's by when it arrives. Between programs no process of
// a program is left, so a signal then stops the runner. While one runs, every ending signal is dropped:
// its sender cannot be told. The kubelet's signal that arrives then is not lost to the pod: the server
// container, which no program can signal, gets one too and stops the runner over the channel.
type Shield struct {
	idle, busy chan os.Signal
}

// NewShield calls stop when an ending signal arrives between programs.
func NewShield(stop func()) *Shield {
	s := &Shield{idle: make(chan os.Signal, 1), busy: make(chan os.Signal, 1)}
	signal.Notify(s.idle, ending...)
	go func() {
		<-s.idle
		stop()
	}()
	return s
}

// raise drops ending signals until the returned function is called, which the caller does once no
// process of the program is left. A nil shield does nothing.
func (s *Shield) raise() func() {
	if s == nil {
		return func() {
			// Nothing to restore: a nil shield raised nothing.
		}
	}
	signal.Notify(s.busy, ending...)
	signal.Stop(s.idle)
	return func() {
		// Stop returns once every signal received so far has been delivered, to the channel nobody reads.
		signal.Stop(s.busy)
		signal.Notify(s.idle, ending...)
	}
}
