//go:build linux

package notify

import (
	"slices"
	"testing"
)

func TestBuildNotifySendArgsPlacesDoubleDashBeforeLeadingDashTitle(t *testing.T) {
	args := buildNotifySendArgs(Request{
		Title:   "-dash-title",
		Body:    "--help",
		Tag:     "modex:test",
		Urgency: UrgencyCritical,
	}, true)

	sepIdx := slices.Index(args, "--")
	if sepIdx < 0 {
		t.Fatalf("expected '--' separator in notify-send args, got %v", args)
	}
	if len(args) <= sepIdx+2 || args[sepIdx+1] != "-dash-title" || args[sepIdx+2] != "--help" {
		t.Fatalf("expected positional title and body immediately after '--', got %v", args)
	}
}
