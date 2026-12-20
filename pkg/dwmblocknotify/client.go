// Package dwmblocknotify surfaces short-lived status messages. On Arch Linux
// the message is pushed to the dwmblocks notifier daemon; on macOS it is shown
// as a system notification. The package name is kept for compatibility with
// the existing dwm-oriented call sites.
package dwmblocknotify

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"assistant/internal/platform"
)

const defaultQueueSize = 64

var errQueueFull = errors.New("notification queue full")

type sender interface {
	Notify(msg string, ttl time.Duration) error
	NotifyQueue(msg string, ttl time.Duration) error
	NotifyClear() error
}

type platformSender struct{}

func (platformSender) Notify(msg string, ttl time.Duration) error {
	return platform.Get().Notify(msg, ttl)
}

func (platformSender) NotifyQueue(msg string, ttl time.Duration) error {
	return platform.Get().NotifyQueue(msg, ttl)
}

func (platformSender) NotifyClear() error {
	return platform.Get().NotifyClear()
}

type opKind int

const (
	opNotify opKind = iota
	opNotifyQueue
	opNotifyClear
)

type notification struct {
	kind opKind
	msg  string
	ttl  time.Duration
}

func (n notification) method() string {
	switch n.kind {
	case opNotify:
		return "PUT"
	case opNotifyQueue:
		return "POST"
	default:
		return "DELETE"
	}
}

// dispatcher serializes notifications through one worker and a bounded queue
// so repeated calls cannot spawn unbounded goroutines.
type dispatcher struct {
	sender sender
	logf   func(string, error)
	queue  chan notification
	done   chan struct{}
	wg     sync.WaitGroup
	once   sync.Once
}

func newDispatcher(s sender, capacity int, logf func(string, error)) *dispatcher {
	if capacity <= 0 {
		capacity = defaultQueueSize
	}
	if logf == nil {
		logf = logErr
	}
	d := &dispatcher{
		sender: s,
		logf:   logf,
		queue:  make(chan notification, capacity),
		done:   make(chan struct{}),
	}
	d.wg.Add(1)
	go d.run()
	return d
}

func (d *dispatcher) run() {
	defer d.wg.Done()
	for {
		select {
		case n := <-d.queue:
			d.dispatch(n)
		case <-d.done:
			for {
				select {
				case n := <-d.queue:
					d.dispatch(n)
				default:
					return
				}
			}
		}
	}
}

func (d *dispatcher) dispatch(n notification) {
	var err error
	switch n.kind {
	case opNotify:
		err = d.sender.Notify(n.msg, n.ttl)
	case opNotifyQueue:
		err = d.sender.NotifyQueue(n.msg, n.ttl)
	case opNotifyClear:
		err = d.sender.NotifyClear()
	}
	if err != nil {
		d.logf(n.method(), err)
	}
}

func (d *dispatcher) enqueue(n notification) {
	select {
	case <-d.done:
		return
	default:
	}
	select {
	case d.queue <- n:
	case <-d.done:
	default:
		d.logf(n.method(), errQueueFull)
	}
}

func (d *dispatcher) close() {
	d.once.Do(func() {
		close(d.done)
		d.wg.Wait()
	})
}

var (
	defaultOnce sync.Once
	defaultDisp *dispatcher
)

func defaultDispatcher() *dispatcher {
	defaultOnce.Do(func() {
		defaultDisp = newDispatcher(platformSender{}, defaultQueueSize, logErr)
	})
	return defaultDisp
}

// POST asynchronously enqueues a message (shown after previous messages expire).
func POST(msg string, ttl time.Duration) {
	defaultDispatcher().enqueue(notification{kind: opNotifyQueue, msg: msg, ttl: ttl})
}

// PUT asynchronously preempts the current message.
func PUT(msg string, ttl time.Duration) {
	defaultDispatcher().enqueue(notification{kind: opNotify, msg: msg, ttl: ttl})
}

// DELETE asynchronously clears the current message and the queue.
func DELETE() {
	defaultDispatcher().enqueue(notification{kind: opNotifyClear})
}

func logErr(method string, err error) {
	fmt.Fprintf(os.Stderr, "dwmblocknotify %s failed: %v\n", method, err)
}
