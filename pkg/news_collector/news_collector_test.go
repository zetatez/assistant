package news_collector

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type fakeProvider struct {
	name  string
	items []Item
}

func (p fakeProvider) Name() string { return p.name }

func (p fakeProvider) Fetch(ctx context.Context, limit int) ([]Item, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return limitItems(cloneItems(p.items), limit), nil
}

func newTestCollector(send func(string, time.Duration), queue int) *Collector {
	c := New()
	c.Register(fakeProvider{
		name: "test",
		items: []Item{
			{Title: "first", Source: "src"},
			{Title: "second", Source: "src"},
			{Title: "third", Source: "src"},
		},
	})
	c.notifier = newNotifier(send, queue)
	return c
}

func waitIdle(t *testing.T, n *notifier) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		n.mu.Lock()
		running := n.running
		n.mu.Unlock()
		if !running {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("notifier did not become idle")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestNotifyCancelsDuringInterval(t *testing.T) {
	sent := make(chan string, 3)
	ttls := make(chan time.Duration, 3)
	c := newTestCollector(func(msg string, ttl time.Duration) {
		sent <- msg
		ttls <- ttl
	}, 2)

	ctx, cancel := context.WithCancel(context.Background())
	if err := c.Notify(ctx, "test", 3, 2*time.Second, time.Hour); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	select {
	case msg := <-sent:
		if msg != "src | first" {
			t.Fatalf("first message = %q", msg)
		}
		if ttl := <-ttls; ttl != 2*time.Second {
			t.Fatalf("ttl = %v", ttl)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for first notification")
	}

	cancel()
	waitIdle(t, c.notifier)
	select {
	case msg := <-sent:
		t.Fatalf("unexpected notification after cancel: %q", msg)
	default:
	}
}

func TestNotifyBoundsQueuedBatches(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var mu sync.Mutex
	var msgs []string
	c := newTestCollector(func(msg string, _ time.Duration) {
		mu.Lock()
		msgs = append(msgs, msg)
		mu.Unlock()
		started <- struct{}{}
		<-release
	}, 1)

	if err := c.Notify(context.Background(), "test", 1, time.Second, time.Second); err != nil {
		t.Fatalf("first Notify: %v", err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for first send")
	}
	if err := c.Notify(context.Background(), "test", 1, time.Second, time.Second); err != nil {
		t.Fatalf("second Notify: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := c.Notify(ctx, "test", 1, time.Second, time.Second)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("third Notify error = %v, want DeadlineExceeded", err)
	}

	close(release)
	waitIdle(t, c.notifier)
	mu.Lock()
	got := append([]string(nil), msgs...)
	mu.Unlock()
	if len(got) != 2 || got[0] != "src | first" || got[1] != "src | first" {
		t.Fatalf("sent messages = %q, want two first items", got)
	}
}

func TestNotifyPreservesOrderWithIntervals(t *testing.T) {
	sent := make(chan string, 3)
	c := newTestCollector(func(msg string, _ time.Duration) {
		sent <- msg
	}, 1)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := c.Notify(ctx, "test", 3, time.Second, 5*time.Millisecond); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	want := []string{"src | first", "src | second", "src | third"}
	for i, w := range want {
		select {
		case msg := <-sent:
			if msg != w {
				t.Fatalf("message %d = %q, want %q", i, msg, w)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for message %d", i)
		}
	}
	cancel()
	waitIdle(t, c.notifier)
}
