// Package relay queues messages and forwards them to a sink.
package relay

import (
	"context"
	"errors"
	"slices"
)

var ErrNoTopic = errors.New("message has no topic")

type Message struct {
	Seq   int
	Topic string
	Body  string
}

type Sink interface {
	Send(ctx context.Context, m Message) error
}

type Relay struct {
	sink     Sink
	queue    []Message
	sessions int
	users    []string
	audit    []string
}

// Enqueue adds a message to the queue and returns the new queue length.
func (r *Relay) Enqueue(m Message) (int, error) {
	if m.Topic == "" {
		return 0, ErrNoTopic
	}
	r.queue = append(r.queue, m)
	return len(r.queue), nil
}

// Flush sends the queued messages in order and returns how many the sink accepted.
func (r *Relay) Flush(ctx context.Context) (int, error) {
	sent := 0
	for _, m := range r.queue {
		if err := r.sink.Send(ctx, m); err != nil {
			return sent, err
		}
		sent++
	}
	r.queue = nil
	return sent, nil
}

// Ping checks that the sink accepts messages.
func (r *Relay) Ping(ctx context.Context) error {
	return r.sink.Send(ctx, Message{Topic: "ping"})
}

// Session runs fn for user and counts the session as open until fn returns.
func (r *Relay) Session(user string, fn func() error) error {
	r.login(user)
	r.sessions++
	defer r.release()
	return fn()
}

func (r *Relay) login(user string) {
	r.users = append(r.users, user)
}

func (r *Relay) release() {
	r.sessions--
}

// Drain empties the queue and returns what was in it.
func (r *Relay) Drain() []Message {
	defer r.note("drain")
	dropped := r.queue
	r.queue = nil
	return dropped
}

// Topics lists the distinct queued topics in first-seen order.
func (r *Relay) Topics() []string {
	var topics []string
	for _, m := range r.queue {
		if !slices.Contains(topics, m.Topic) {
			topics = append(topics, m.Topic)
		}
	}
	return topics
}

// Oldest returns the queued message with the lowest sequence number. The queue must not be empty.
func (r *Relay) Oldest() Message {
	oldest := r.queue[0]
	for _, m := range r.queue {
		if m.Seq < oldest.Seq {
			oldest = m
		}
	}
	return oldest
}

// Announce records one audit entry per topic.
func (r *Relay) Announce(topics []string) {
	for _, topic := range topics {
		r.note(topic)
	}
}

func (r *Relay) note(event string) {
	r.audit = append(r.audit, event)
}
