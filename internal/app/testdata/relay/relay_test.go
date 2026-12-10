package relay

import (
	"context"
	"errors"
	"slices"
	"testing"
)

type recorder struct {
	got  []Message
	fail error
}

func (s *recorder) Send(ctx context.Context, m Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.fail != nil {
		return s.fail
	}
	s.got = append(s.got, m)
	return nil
}

func TestEnqueue(t *testing.T) {
	r := &Relay{}
	n, err := r.Enqueue(Message{Topic: "a"})
	if n != 1 || err != nil {
		t.Fatalf("Enqueue = %d, %v; want 1, nil", n, err)
	}
	if _, err := r.Enqueue(Message{}); !errors.Is(err, ErrNoTopic) {
		t.Errorf("Enqueue without a topic = %v, want ErrNoTopic", err)
	}
}

func TestFlush(t *testing.T) {
	sink := &recorder{}
	r := &Relay{sink: sink, queue: []Message{{Topic: "a"}, {Topic: "b"}}}
	if _, err := r.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sink.got) != 2 || len(r.queue) != 0 {
		t.Errorf("sink got %d messages and %d stay queued, want 2 and 0", len(sink.got), len(r.queue))
	}
}

func TestFlushStopsOnError(t *testing.T) {
	boom := errors.New("boom")
	r := &Relay{sink: &recorder{fail: boom}, queue: []Message{{Topic: "a"}}}
	if _, err := r.Flush(context.Background()); !errors.Is(err, boom) {
		t.Errorf("Flush = %v, want boom", err)
	}
}

func TestFlushCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := &Relay{sink: &recorder{}, queue: []Message{{Topic: "a"}}}
	if _, err := r.Flush(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Flush with a cancelled context = %v, want context.Canceled", err)
	}
}

func TestPing(t *testing.T) {
	sink := &recorder{}
	r := &Relay{sink: sink}
	if err := r.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sink.got) != 1 || sink.got[0].Topic != "ping" {
		t.Errorf("sink got %v, want one ping", sink.got)
	}
}

func TestSession(t *testing.T) {
	r := &Relay{}
	ran := false
	err := r.Session("ada", func() error {
		ran = true
		return nil
	})
	if err != nil || !ran {
		t.Fatalf("Session = %v, ran %v; want nil and the callback run", err, ran)
	}
	if r.sessions != 0 {
		t.Errorf("%d sessions stay open, want 0", r.sessions)
	}
}

func TestDrain(t *testing.T) {
	r := &Relay{queue: []Message{{Topic: "a"}, {Topic: "b"}}}
	if got := r.Drain(); len(got) != 2 || len(r.queue) != 0 {
		t.Errorf("Drain returned %d messages and left %d, want 2 and 0", len(got), len(r.queue))
	}
}

func TestTopics(t *testing.T) {
	r := &Relay{queue: []Message{{Topic: "a"}, {Topic: "b"}, {Topic: "a"}}}
	if got, want := r.Topics(), []string{"a", "b"}; !slices.Equal(got, want) {
		t.Errorf("Topics = %v, want %v", got, want)
	}
}

func TestOldest(t *testing.T) {
	r := &Relay{queue: []Message{{Seq: 7, Topic: "a"}}}
	if got := r.Oldest(); got.Seq != 7 {
		t.Errorf("Oldest = %+v, want sequence 7", got)
	}
}

func TestAnnounce(t *testing.T) {
	r := &Relay{}
	r.Announce([]string{"a", "b"})
	if len(r.audit) != 2 {
		t.Errorf("audit holds %d entries, want 2", len(r.audit))
	}
}
