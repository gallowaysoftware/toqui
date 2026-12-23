package handlers

import (
	"time"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
)

// chatHeartbeatInterval is how long the chat stream may carry nothing before a
// heartbeat is sent. Proxies drop a connection that has been idle for a minute
// by default (nginx's proxy_read_timeout, most load balancers), and some for
// thirty seconds; at 15 s two heartbeats in a row can be lost or late and the
// next still arrives inside the minute.
const chatHeartbeatInterval = 15 * time.Second

type chatSender interface {
	Send(*toquiv1.SendMessageResponse) error
}

// heartbeatStream is the chat stream with a heartbeat on it. A connect stream
// takes one Send at a time, so every send of the request goes through Send
// and its lock, the heartbeat's own included.
type heartbeatStream struct {
	out      chatSender
	interval time.Duration

	// A channel, not a sync.Mutex: a test on a fake clock (testing/synctest)
	// can only let time pass while a goroutine waits on a channel.
	sending  chan struct{}
	lastSent time.Time

	stop chan struct{}
	done chan struct{}
}

func startHeartbeat(out chatSender, interval time.Duration) *heartbeatStream {
	s := &heartbeatStream{
		out:      out,
		interval: interval,
		sending:  make(chan struct{}, 1),
		lastSent: time.Now(),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	go s.beat()
	return s
}

func (s *heartbeatStream) Send(msg *toquiv1.SendMessageResponse) error {
	s.sending <- struct{}{}
	defer func() { <-s.sending }()
	err := s.out.Send(msg)
	s.lastSent = time.Now()
	return err
}

// Stop ends the heartbeat and returns once none is being sent: the stream
// must not be written to after its handler has returned.
func (s *heartbeatStream) Stop() {
	close(s.stop)
	<-s.done
}

func (s *heartbeatStream) beat() {
	defer close(s.done)
	timer := time.NewTimer(s.interval)
	defer timer.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-timer.C:
		}
		s.sending <- struct{}{}
		idle := time.Since(s.lastSent)
		if idle >= s.interval {
			// A failed heartbeat needs no handling: the request's next send fails too.
			_ = s.out.Send(&toquiv1.SendMessageResponse{
				Event: &toquiv1.SendMessageResponse_Heartbeat{Heartbeat: &toquiv1.Heartbeat{}},
			})
			s.lastSent = time.Now()
			idle = 0
		}
		<-s.sending
		timer.Reset(s.interval - idle)
	}
}
