package api

import (
	"strings"
	"testing"
)

func TestLifeEventCitedMessage(t *testing.T) {
	if got := lifeEventCitedMessage("Register"); !strings.Contains(got, `the source "Register"`) {
		t.Errorf("titled message = %q, want it to name the source", got)
	}
	if got := lifeEventCitedMessage(""); strings.Contains(got, `""`) || !strings.Contains(got, "cited from a source") {
		t.Errorf("untitled message = %q, want no empty quoted title", got)
	}
}
