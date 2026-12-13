package kube

import (
	"os"
	"testing"
)

func TestStdinHasData(t *testing.T) {
	old := os.Stdin
	defer func() { os.Stdin = old }()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close(); _ = w.Close() }()
	os.Stdin = r
	if !stdinHasData() {
		t.Error("a pipe carries data and must be attached")
	}

	f, err := os.CreateTemp(t.TempDir(), "in")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	os.Stdin = f
	if !stdinHasData() {
		t.Error("a redirected file carries data and must be attached")
	}

	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = null.Close() }()
	os.Stdin = null
	if stdinHasData() {
		t.Error("/dev/null is already at EOF: attaching it cuts the output short")
	}
}
