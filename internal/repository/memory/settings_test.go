package memory_test

import (
	"testing"

	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/cacack/my-family/internal/testutil/settingstest"
)

func TestSettingsStore(t *testing.T) {
	store := memory.NewSettingsStore()
	settingstest.Run(t, store)

	store.Reset()
	if include, err := store.BackupIncludesMedia(t.Context()); err != nil || !include {
		t.Errorf("BackupIncludesMedia() after Reset = %v, %v; want the default, true", include, err)
	}
}
