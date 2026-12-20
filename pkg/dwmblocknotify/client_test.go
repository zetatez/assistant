package dwmblocknotify

import (
	"errors"
	"sync"
	"testing"
	"time"
)

type fakeSender struct {
	mu      sync.Mutex
	ops     []notification
	started chan notification
	release chan struct{}
}

func (f *fakeSender) record(n notification) error {
	f.mu.Lock()
	f.ops = append(f.ops, n)
	f.mu.Unlock()
	if f.started != nil {
		f.started <- n
	}
	if f.release != nil {
		<-f.release
	}
	return nil
}

func (f *fakeSender) Notify(msg string, ttl time.Duration) error {
	return f.record(notification{kind: opNotify, msg: msg, ttl: ttl})
}

func (f *fakeSender) NotifyQueue(msg string, ttl time.Duration) error {
	return f.record(notification{kind: opNotifyQueue, msg: msg, ttl: ttl})
}

func (f *fakeSender) NotifyClear() error {
	return f.record(notification{kind: opNotifyClear})
}

func (f *fakeSender) snapshot() []notification {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]notification(nil), f.ops...)
}

func TestDispatcherPreservesOrder(t *testing.T) {
	sender := &fakeSender{started: make(chan notification, 3)}
	d := newDispatcher(sender, 8, nil)
	defer d.close()

	d.enqueue(notification{kind: opNotifyQueue, msg: "one", ttl: time.Second})
	d.enqueue(notification{kind: opNotify, msg: "two", ttl: 2 * time.Second})
	d.enqueue(notification{kind: opNotifyClear})

	for i := 0; i < 3; i++ {
		select {
		case <-sender.started:
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for dispatcher")
		}
	}

	ops := sender.snapshot()
	if len(ops) != 3 {
		t.Fatalf("got %d operations, want 3", len(ops))
	}
	want := []opKind{opNotifyQueue, opNotify, opNotifyClear}
	wantMsgs := []string{"one", "two", ""}
	for i, op := range ops {
		if op.kind != want[i] || op.msg != wantMsgs[i] {
			t.Fatalf("op %d = %+v, want kind %v msg %q", i, op, want[i], wantMsgs[i])
		}
	}
}

func TestDispatcherBoundsQueue(t *testing.T) {
	sender := &fakeSender{
		started: make(chan notification, 1),
		release: make(chan struct{}),
	}
	var mu sync.Mutex
	var logged []error
	d := newDispatcher(sender, 1, func(_ string, err error) {
		mu.Lock()
		logged = append(logged, err)
		mu.Unlock()
	})
	defer d.close()

	d.enqueue(notification{kind: opNotify, msg: "running"})
	select {
	case <-sender.started:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for first send")
	}
	d.enqueue(notification{kind: opNotify, msg: "queued"})
	d.enqueue(notification{kind: opNotify, msg: "dropped"})

	mu.Lock()
	got := append([]error(nil), logged...)
	mu.Unlock()
	if len(got) != 1 || !errors.Is(got[0], errQueueFull) {
		t.Fatalf("logged = %v, want one errQueueFull", got)
	}

	close(sender.release)
	d.close()
	ops := sender.snapshot()
	if len(ops) != 2 {
		t.Fatalf("dispatched %d operations, want 2", len(ops))
	}
	if ops[0].msg != "running" || ops[1].msg != "queued" {
		t.Fatalf("dispatched messages = %q, %q", ops[0].msg, ops[1].msg)
	}
}

func TestDispatcherCloseWaitsForInFlight(t *testing.T) {
	sender := &fakeSender{
		started: make(chan notification, 1),
		release: make(chan struct{}),
	}
	d := newDispatcher(sender, 2, nil)
	d.enqueue(notification{kind: opNotify, msg: "in-flight"})
	select {
	case <-sender.started:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for send")
	}

	closed := make(chan struct{})
	go func() {
		d.close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Fatal("close returned while send was still in flight")
	case <-time.After(20 * time.Millisecond):
	}

	close(sender.release)
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for close")
	}
}
