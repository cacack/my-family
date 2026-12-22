package command

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"

	"github.com/cacack/my-family/internal/repository/memory"
)

// BenchmarkImportBatching measures the wall time of a GEDCOM import, which
// stores its records in one transaction (ADR-018, #2192), against the same
// import with no transaction, which commits each append and each projection
// write on its own as every import did before ADR-018. It imports
// syntheticGedcom into a new database on SQLite (on disk) and on PostgreSQL
// (skipped without Docker or MYFAMILY_TEST_POSTGRES_URL), with the in-memory
// store as the floor. Run it with -benchtime=1x, for example
//
//	go test ./internal/command -run '^$' -bench ImportBatching -benchtime 1x -timeout 60m
//
// and set the file's people with MYFAMILY_BENCH_PEOPLE (default 50000).
func BenchmarkImportBatching(b *testing.B) {
	people := 50_000
	if n, err := strconv.Atoi(os.Getenv("MYFAMILY_BENCH_PEOPLE")); err == nil && n > 0 {
		people = n
	}
	file := syntheticGedcom(people)

	backends := []struct {
		name string
		open func(testing.TB) *Handler
	}{
		{"memory", func(testing.TB) *Handler { return NewHandler(memory.NewEventStore(), memory.NewReadModelStore()) }},
		{"sqlite", sqliteImportHandler},
		{"postgres", postgresImportHandler},
	}
	for _, backend := range backends {
		for _, transaction := range []bool{true, false} {
			if backend.name == "memory" && !transaction {
				continue // the in-memory store has no transaction
			}
			name := "one transaction"
			if !transaction {
				name = "no transaction (before ADR-018)"
			}
			b.Run(fmt.Sprintf("%d people/%s/%s", people, backend.name, name), func(b *testing.B) {
				for b.Loop() {
					h := backend.open(b)
					if !transaction {
						h = h.WithTreeTransactor(nil)
					}
					result, err := h.ImportGedcom(context.Background(), ImportGedcomInput{Filename: "bench.ged", FileSize: int64(len(file)), Reader: bytes.NewReader(file)})
					if err != nil {
						b.Fatal(err)
					}
					b.ReportMetric(float64(result.PersonsImported), "persons")
					b.ReportMetric(float64(result.FamiliesImported), "families")
					b.ReportMetric(float64(len(result.Errors)), "errors")
				}
			})
		}
	}
}
