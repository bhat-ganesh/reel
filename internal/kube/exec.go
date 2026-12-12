package kube

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/term"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/streaming/pkg/httpstream"
)

// Exec runs cmd in a pod container, with a raw TTY when stdin is a terminal.
func (c *Client) Exec(ctx context.Context, pod, container string, cmd []string) error {
	stdinFd := int(os.Stdin.Fd())
	tty := term.IsTerminal(stdinFd) && term.IsTerminal(int(os.Stdout.Fd()))

	req := c.CS.CoreV1().RESTClient().Post().
		Resource("pods").Namespace(c.Namespace).Name(pod).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: container,
			Command:   cmd,
			Stdin:     true,
			Stdout:    true,
			Stderr:    !tty,
			TTY:       tty,
		}, scheme.ParameterCodec)

	ws, err := remotecommand.NewWebSocketExecutor(c.Config, "GET", req.URL().String())
	if err != nil {
		return err
	}
	spdy, err := remotecommand.NewSPDYExecutor(c.Config, "POST", req.URL())
	if err != nil {
		return err
	}
	ex, err := remotecommand.NewFallbackExecutor(ws, spdy, httpstream.IsUpgradeFailure)
	if err != nil {
		return err
	}

	opts := remotecommand.StreamOptions{Stdin: os.Stdin, Stdout: os.Stdout, Tty: tty}
	if !tty {
		opts.Stderr = os.Stderr
		return ex.StreamWithContext(ctx, opts)
	}

	old, err := term.MakeRaw(stdinFd)
	if err != nil {
		return err
	}
	defer func() { _ = term.Restore(stdinFd, old) }()
	sizes := newSizeQueue(int(os.Stdout.Fd()))
	defer sizes.stop()
	opts.TerminalSizeQueue = sizes
	return ex.StreamWithContext(ctx, opts)
}

type sizeQueue struct {
	ch   chan remotecommand.TerminalSize
	sig  chan os.Signal
	done chan struct{}
}

func newSizeQueue(fd int) *sizeQueue {
	q := &sizeQueue{ch: make(chan remotecommand.TerminalSize, 1), sig: make(chan os.Signal, 1), done: make(chan struct{})}
	send := func() {
		if w, h, err := term.GetSize(fd); err == nil {
			select {
			case q.ch <- remotecommand.TerminalSize{Width: uint16(w), Height: uint16(h)}:
			default:
			}
		}
	}
	send()
	signal.Notify(q.sig, syscall.SIGWINCH)
	go func() {
		for {
			select {
			case <-q.sig:
				send()
			case <-q.done:
				return
			}
		}
	}()
	return q
}

func (q *sizeQueue) Next() *remotecommand.TerminalSize {
	select {
	case s := <-q.ch:
		return &s
	case <-q.done:
		return nil
	}
}

func (q *sizeQueue) stop() { signal.Stop(q.sig); close(q.done) }
