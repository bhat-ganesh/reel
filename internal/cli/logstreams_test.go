package cli

import (
	"strings"
	"testing"
)

func TestCheckFollowLimit(t *testing.T) {
	if err := checkFollowLimit(maxLogStreams, true); err != nil {
		t.Fatalf("exactly the limit is allowed: %v", err)
	}
	err := checkFollowLimit(maxLogStreams+1, true)
	if err == nil || !strings.Contains(err.Error(), "--no-follow") || !strings.Contains(err.Error(), "<part>") {
		t.Fatalf("following over the limit must be refused with a way out, got %v", err)
	}
	if err := checkFollowLimit(500, false); err != nil {
		t.Fatalf("without following any number is fine (streams are queued): %v", err)
	}
}
