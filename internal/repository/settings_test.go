package repository

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestTreeSettings_Validate(t *testing.T) {
	tests := []struct {
		years   int
		wantErr bool
	}{
		{MinLivingThresholdYears - 1, true},
		{MinLivingThresholdYears, false},
		{110, false},
		{MaxLivingThresholdYears, false},
		{MaxLivingThresholdYears + 1, true},
	}
	for _, tt := range tests {
		settings := DefaultTreeSettings()
		settings.LivingThresholdYears = tt.years
		err := settings.Validate(true)
		if (err != nil) != tt.wantErr {
			t.Errorf("Validate(%d years) = %v, wantErr %v", tt.years, err, tt.wantErr)
		}
	}
	if err := DefaultTreeSettings().Validate(true); err != nil {
		t.Errorf("the defaults are invalid: %v", err)
	}
}

func TestTreeSettings_ValidateAnonymousAccess(t *testing.T) {
	if got := DefaultTreeSettings().AnonymousAccess; got != AnonymousAccessNone {
		t.Errorf("default anonymous access = %q, want none", got)
	}
	for _, access := range []AnonymousAccess{"", "editor", "public"} {
		settings := DefaultTreeSettings()
		settings.AnonymousAccess = access
		if err := settings.Validate(true); err == nil {
			t.Errorf("Validate(anonymous access %q) = nil, want an error", access)
		}
	}
}

// An owner may let visitors in only while the kill switch
// (AnonymousViewingProtected) leaves anonymous viewing on; closing the tree to
// them is always allowed.
func TestTreeSettings_ValidateKillSwitch(t *testing.T) {
	tests := []struct {
		access    AnonymousAccess
		protected bool
		want      error
	}{
		{AnonymousAccessViewer, true, nil},
		{AnonymousAccessViewer, false, ErrAnonymousViewingUnprotected},
		{AnonymousAccessNone, true, nil},
		{AnonymousAccessNone, false, nil},
	}
	for _, tt := range tests {
		settings := DefaultTreeSettings()
		settings.AnonymousAccess = tt.access
		if err := settings.Validate(tt.protected); !errors.Is(err, tt.want) {
			t.Errorf("Validate(%s, protected %v) = %v, want %v", tt.access, tt.protected, err, tt.want)
		}
	}
}

// The e2e suite skips its visitor cases on exactly this refusal
// (VISITORS_SWITCHED_OFF in web/e2e/accounts-server.ts), and meets it only once
// the kill switch is pulled. Change both together.
func TestErrAnonymousViewingUnprotected_WordingE2EMatches(t *testing.T) {
	const want = "anonymous viewing cannot be turned on: this server was built with anonymous viewing switched off"
	if got := ErrAnonymousViewingUnprotected.Error(); got != want {
		t.Errorf("ErrAnonymousViewingUnprotected = %q, want %q", got, want)
	}
}

func TestTreeSettingsFrom(t *testing.T) {
	if got := TreeSettingsFrom(context.Background()); got != DefaultTreeSettings() {
		t.Errorf("TreeSettingsFrom(empty) = %+v, want the defaults", got)
	}
	want := TreeSettings{LivingThresholdYears: 90, ViewersSeeLiving: false}
	if got := TreeSettingsFrom(ContextWithTreeSettings(context.Background(), want)); got != want {
		t.Errorf("TreeSettingsFrom = %+v, want %+v", got, want)
	}
}

func TestTreeSettings_LivingCutoff(t *testing.T) {
	now := time.Date(2026, 11, 19, 15, 0, 0, 0, time.UTC)
	got := TreeSettings{LivingThresholdYears: 90}.LivingCutoff(now)
	if want := time.Date(1936, 11, 19, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("LivingCutoff = %v, want %v", got, want)
	}
}
