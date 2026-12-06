package exporter_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/exporter"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// Test helpers

func setupTestStore(t *testing.T) *memory.ReadModelStore {
	t.Helper()
	return memory.NewReadModelStore()
}

func createTestPerson(t *testing.T, store *memory.ReadModelStore, givenName, surname string, gender domain.Gender) repository.PersonReadModel {
	t.Helper()
	now := time.Now()
	person := repository.PersonReadModel{
		ID:           uuid.New(),
		GivenName:    givenName,
		Surname:      surname,
		FullName:     givenName + " " + surname,
		Gender:       gender,
		BirthDateRaw: "15 JAN 1850",
		BirthPlace:   "Springfield, IL",
		DeathDateRaw: "20 MAR 1920",
		DeathPlace:   "Chicago, IL",
		Notes:        "Test person",
		Version:      1,
		UpdatedAt:    now,
	}
	err := store.SavePerson(context.Background(), domain.MainBranchID, &person)
	require.NoError(t, err)
	return person
}

func createTestFamily(t *testing.T, store *memory.ReadModelStore, partner1, partner2 *repository.PersonReadModel) repository.FamilyReadModel {
	t.Helper()
	now := time.Now()
	family := repository.FamilyReadModel{
		ID:               uuid.New(),
		RelationshipType: domain.RelationMarriage,
		MarriageDateRaw:  "10 JUN 1875",
		MarriagePlace:    "Springfield, IL",
		ChildCount:       0,
		Version:          1,
		UpdatedAt:        now,
	}
	if partner1 != nil {
		family.Partner1ID = &partner1.ID
		family.Partner1GivenName = partner1.GivenName
		family.Partner1Surname = partner1.Surname
	}
	if partner2 != nil {
		family.Partner2ID = &partner2.ID
		family.Partner2GivenName = partner2.GivenName
		family.Partner2Surname = partner2.Surname
	}
	err := store.SaveFamily(context.Background(), domain.MainBranchID, &family)
	require.NoError(t, err)
	return family
}

// JSON Exporter Tests

func TestJSONExporter_ExportTree_Empty(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypeAll,
	})

	require.NoError(t, err)
	assert.Equal(t, 0, result.PersonsExported)
	assert.Equal(t, 0, result.FamiliesExported)
	assert.Greater(t, result.BytesWritten, int64(0))

	// Verify valid JSON structure
	var data exporter.TreeExport
	err = json.Unmarshal(buf.Bytes(), &data)
	require.NoError(t, err)
	assert.Empty(t, data.Persons)
	assert.Empty(t, data.Families)
}

func TestJSONExporter_ExportTree_WithData(t *testing.T) {
	store := setupTestStore(t)

	// Create test data
	person1 := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	person2 := createTestPerson(t, store, "Jane", "Smith", domain.GenderFemale)
	family := createTestFamily(t, store, &person1, &person2)

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypeAll,
	})

	require.NoError(t, err)
	assert.Equal(t, 2, result.PersonsExported)
	assert.Equal(t, 1, result.FamiliesExported)
	assert.Greater(t, result.BytesWritten, int64(0))

	// Verify valid JSON with all data
	var data exporter.TreeExport
	err = json.Unmarshal(buf.Bytes(), &data)
	require.NoError(t, err)
	assert.Len(t, data.Persons, 2)
	assert.Len(t, data.Families, 1)

	// Check person data is included
	personNames := make([]string, len(data.Persons))
	for i, p := range data.Persons {
		personNames[i] = p.FullName
	}
	assert.Contains(t, personNames, "John Doe")
	assert.Contains(t, personNames, "Jane Smith")

	// Check family data is included
	assert.Equal(t, family.ID.String(), data.Families[0].ID.String())
}

func TestJSONExporter_ExportPersons_Empty(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypePersons,
	})

	require.NoError(t, err)
	assert.Equal(t, 0, result.PersonsExported)

	// Verify valid JSON array
	var data []repository.PersonReadModel
	err = json.Unmarshal(buf.Bytes(), &data)
	require.NoError(t, err)
	assert.Empty(t, data)
}

func TestJSONExporter_ExportPersons_WithData(t *testing.T) {
	store := setupTestStore(t)

	// Create test persons
	person1 := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	person2 := createTestPerson(t, store, "Jane", "Smith", domain.GenderFemale)
	_ = person1
	_ = person2

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypePersons,
	})

	require.NoError(t, err)
	assert.Equal(t, 2, result.PersonsExported)
	assert.Equal(t, 0, result.FamiliesExported)

	// Verify valid JSON array
	var data []repository.PersonReadModel
	err = json.Unmarshal(buf.Bytes(), &data)
	require.NoError(t, err)
	assert.Len(t, data, 2)
}

func TestJSONExporter_ExportFamilies_Empty(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypeFamilies,
	})

	require.NoError(t, err)
	assert.Equal(t, 0, result.FamiliesExported)

	// Verify valid JSON array
	var data []repository.FamilyReadModel
	err = json.Unmarshal(buf.Bytes(), &data)
	require.NoError(t, err)
	assert.Empty(t, data)
}

func TestJSONExporter_ExportFamilies_WithData(t *testing.T) {
	store := setupTestStore(t)

	// Create test data
	person1 := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	person2 := createTestPerson(t, store, "Jane", "Smith", domain.GenderFemale)
	_ = createTestFamily(t, store, &person1, &person2)
	_ = createTestFamily(t, store, nil, nil) // Empty family

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypeFamilies,
	})

	require.NoError(t, err)
	assert.Equal(t, 0, result.PersonsExported)
	assert.Equal(t, 2, result.FamiliesExported)

	// Verify valid JSON array
	var data []repository.FamilyReadModel
	err = json.Unmarshal(buf.Bytes(), &data)
	require.NoError(t, err)
	assert.Len(t, data, 2)
}

func TestJSONExporter_InvalidEntityType(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	_, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: "invalid",
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported entity type")
}

func TestCSVExporter_InvalidEntityType(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	_, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: "invalid",
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported entity type")
}

// CSV Exporter Tests

func TestCSVExporter_ExportPersons_Empty(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypePersons,
	})

	require.NoError(t, err)
	assert.Equal(t, 0, result.PersonsExported)
	assert.Greater(t, result.BytesWritten, int64(0)) // Headers still written

	// Verify valid CSV with headers only
	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 1) // Headers only
	assert.Equal(t, exporter.DefaultPersonFields, records[0])
}

func TestCSVExporter_ExportPersons_WithData(t *testing.T) {
	store := setupTestStore(t)

	// Create test persons
	_ = createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	_ = createTestPerson(t, store, "Jane", "Smith", domain.GenderFemale)

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypePersons,
	})

	require.NoError(t, err)
	assert.Equal(t, 2, result.PersonsExported)

	// Verify valid CSV
	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 3) // Header + 2 data rows

	// Check headers are default fields
	assert.Equal(t, exporter.DefaultPersonFields, records[0])

	// Check data contains expected values
	allData := buf.String()
	assert.Contains(t, allData, "John")
	assert.Contains(t, allData, "Doe")
	assert.Contains(t, allData, "Jane")
	assert.Contains(t, allData, "Smith")
}

func TestCSVExporter_ExportPersons_CustomFields(t *testing.T) {
	store := setupTestStore(t)

	// Create test person
	_ = createTestPerson(t, store, "John", "Doe", domain.GenderMale)

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	customFields := []string{"id", "surname", "given_name"}
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypePersons,
		Fields:     customFields,
	})

	require.NoError(t, err)
	assert.Equal(t, 1, result.PersonsExported)

	// Verify CSV has only custom fields
	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 2) // Header + 1 data row

	// Check headers match custom fields
	assert.Equal(t, customFields, records[0])

	// Check row has only 3 columns
	assert.Len(t, records[1], 3)
}

// TestCSVExporter_EscapesFormulaCells verifies that cells which a spreadsheet
// would evaluate as a formula are prefixed with a single quote (#1126), while
// ordinary values and numeric columns pass through unchanged.
func TestCSVExporter_EscapesFormulaCells(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{"equals", "=HYPERLINK(\"http://x\")", "'=HYPERLINK(\"http://x\")"},
		{"plus", "+1+2", "'+1+2"},
		{"minus", "-2+3", "'-2+3"},
		{"at", "@SUM(A1)", "'@SUM(A1)"},
		{"tab", "\t=1", "'\t=1"},
		{"carriage return", "\r=1", "'\r=1"},
		{"normal", "John", "John"},
		{"empty", "", ""},
		{"formula char not leading", "Mary-Ann = Jo", "Mary-Ann = Jo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := setupTestStore(t)
			_ = createTestPerson(t, store, tt.value, "Doe", domain.GenderMale)

			var buf bytes.Buffer
			_, err := exporter.NewDataExporter(store).Export(context.Background(), &buf, exporter.ExportOptions{
				Format:     exporter.FormatCSV,
				EntityType: exporter.EntityTypePersons,
				Fields:     []string{"given_name", "version"},
			})
			require.NoError(t, err)

			records, err := csv.NewReader(strings.NewReader(buf.String())).ReadAll()
			require.NoError(t, err)
			require.Len(t, records, 2)
			assert.Equal(t, tt.want, records[1][0])
			assert.Equal(t, "1", records[1][1], "numeric column must not be escaped")
		})
	}
}

// TestCSVExporter_EscapesFormulaCells_AllEntityTypes verifies that every CSV
// writer, not only persons, escapes formula-leading free-text cells (#1126).
func TestCSVExporter_EscapesFormulaCells_AllEntityTypes(t *testing.T) {
	const payload = "=HYPERLINK(\"http://x\")"
	ctx := context.Background()
	tests := []struct {
		name       string
		entityType exporter.EntityType
		field      string
		seed       func(t *testing.T, store *memory.ReadModelStore)
	}{
		{"families", exporter.EntityTypeFamilies, "marriage_place", func(t *testing.T, store *memory.ReadModelStore) {
			f := createTestFamily(t, store, nil, nil)
			f.MarriagePlace = payload
			require.NoError(t, store.SaveFamily(ctx, domain.MainBranchID, &f))
		}},
		{"sources", exporter.EntityTypeSources, "title", func(t *testing.T, store *memory.ReadModelStore) {
			_ = createTestSource(t, store, payload, "Author")
		}},
		{"citations", exporter.EntityTypeCitations, "quoted_text", func(t *testing.T, store *memory.ReadModelStore) {
			s := createTestSource(t, store, "Title", "Author")
			c := createTestCitation(t, store, &s, uuid.New())
			c.QuotedText = payload
			require.NoError(t, store.SaveCitation(ctx, domain.MainBranchID, &c))
		}},
		{"events", exporter.EntityTypeEvents, "description", func(t *testing.T, store *memory.ReadModelStore) {
			e := createTestEvent(t, store, "person", uuid.New())
			e.Description = payload
			require.NoError(t, store.SaveEvent(ctx, domain.MainBranchID, &e))
		}},
		{"attributes", exporter.EntityTypeAttributes, "value", func(t *testing.T, store *memory.ReadModelStore) {
			a := createTestAttribute(t, store, uuid.New())
			a.Value = payload
			require.NoError(t, store.SaveAttribute(ctx, domain.MainBranchID, &a))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := setupTestStore(t)
			tt.seed(t, store)

			var buf bytes.Buffer
			_, err := exporter.NewDataExporter(store).Export(ctx, &buf, exporter.ExportOptions{
				Format:     exporter.FormatCSV,
				EntityType: tt.entityType,
				Fields:     []string{tt.field},
			})
			require.NoError(t, err)

			records, err := csv.NewReader(strings.NewReader(buf.String())).ReadAll()
			require.NoError(t, err)
			require.Len(t, records, 2)
			assert.Equal(t, "'"+payload, records[1][0])
		})
	}
}

func TestCSVExporter_ExportPersons_InvalidField(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	_, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypePersons,
		Fields:     []string{"id", "invalid_field"},
	})

	require.Error(t, err)
	assert.ErrorIs(t, err, exporter.ErrInvalidFields)
	assert.Contains(t, err.Error(), "invalid fields")
	assert.Contains(t, err.Error(), "invalid_field")
}

func TestCSVExporter_ExportFamilies_Empty(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeFamilies,
	})

	require.NoError(t, err)
	assert.Equal(t, 0, result.FamiliesExported)

	// Verify valid CSV with headers only
	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 1) // Headers only
	assert.Equal(t, exporter.DefaultFamilyFields, records[0])
}

func TestCSVExporter_ExportFamilies_WithData(t *testing.T) {
	store := setupTestStore(t)

	// Create test data
	person1 := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	person2 := createTestPerson(t, store, "Jane", "Smith", domain.GenderFemale)
	_ = createTestFamily(t, store, &person1, &person2)

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeFamilies,
	})

	require.NoError(t, err)
	assert.Equal(t, 1, result.FamiliesExported)

	// Verify valid CSV
	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 2) // Header + 1 data row

	// Bind given name to surname per partner so a regression that swapped
	// surnames between partners (e.g., "John Smith" / "Jane Doe") would fail
	// here. Look up each name column by header index and assert the matching
	// values land together.
	headers := records[0]
	row := records[1]
	idx := func(col string) int {
		for i, h := range headers {
			if h == col {
				return i
			}
		}
		t.Fatalf("missing column %q in CSV header %v", col, headers)
		return -1
	}
	assert.Equal(t, "John", row[idx("partner1_given_name")])
	assert.Equal(t, "Doe", row[idx("partner1_surname")])
	assert.Equal(t, "Jane", row[idx("partner2_given_name")])
	assert.Equal(t, "Smith", row[idx("partner2_surname")])
	assert.Contains(t, buf.String(), "marriage")
}

// TestCSVExporter_DeprecatedFamilyNameFields covers backward compatibility for
// callers (saved export configs, scripts) that still pass the pre-#483 field
// keys "partner1_name" / "partner2_name". They must validate and render the
// trimmed "given surname" concatenation.
func TestCSVExporter_DeprecatedFamilyNameFields(t *testing.T) {
	store := setupTestStore(t)
	person1 := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	person2 := createTestPerson(t, store, "Jane", "Smith", domain.GenderFemale)
	_ = createTestFamily(t, store, &person1, &person2)

	exp := exporter.NewDataExporter(store)
	var buf bytes.Buffer
	_, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeFamilies,
		Fields:     []string{"id", "partner1_name", "partner2_name"},
	})
	require.NoError(t, err)

	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 2)
	assert.Equal(t, []string{"id", "partner1_name", "partner2_name"}, records[0])
	assert.Equal(t, "John Doe", records[1][1])
	assert.Equal(t, "Jane Smith", records[1][2])
}

func TestCSVExporter_ExportFamilies_CustomFields(t *testing.T) {
	store := setupTestStore(t)

	// Create test data
	person1 := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	person2 := createTestPerson(t, store, "Jane", "Smith", domain.GenderFemale)
	_ = createTestFamily(t, store, &person1, &person2)

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	customFields := []string{"id", "partner1_given_name", "partner1_surname", "partner2_given_name", "partner2_surname"}
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeFamilies,
		Fields:     customFields,
	})

	require.NoError(t, err)
	assert.Equal(t, 1, result.FamiliesExported)

	// Verify CSV has only custom fields
	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 2) // Header + 1 data row

	// Check headers match custom fields
	assert.Equal(t, customFields, records[0])

	// Check row has only 5 columns
	assert.Len(t, records[1], 5)
}

func TestCSVExporter_ExportFamilies_InvalidField(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	_, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeFamilies,
		Fields:     []string{"id", "nonexistent_field"},
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid fields")
	assert.Contains(t, err.Error(), "nonexistent_field")
}

func TestCSVExporter_EntityTypeAll_NotSupported(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	_, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeAll,
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "not supported for CSV export")
}

// Format Tests

func TestExporter_UnsupportedFormat(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	_, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     "xml",
		EntityType: exporter.EntityTypeAll,
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported export format")
}

// Field Value Tests

func TestCSVExporter_AllPersonFieldValues(t *testing.T) {
	store := setupTestStore(t)
	now := time.Now()

	// Create person with all fields populated
	person := repository.PersonReadModel{
		ID:           uuid.New(),
		GivenName:    "John",
		Surname:      "Doe",
		FullName:     "John Doe",
		Gender:       domain.GenderMale,
		BirthDateRaw: "15 JAN 1850",
		BirthPlace:   "Springfield, IL",
		DeathDateRaw: "20 MAR 1920",
		DeathPlace:   "Chicago, IL",
		Notes:        "Test notes",
		Version:      5,
		UpdatedAt:    now,
	}
	err := store.SavePerson(context.Background(), domain.MainBranchID, &person)
	require.NoError(t, err)

	exp := exporter.NewDataExporter(store)

	// Test all available person fields
	allFields := []string{
		"id", "given_name", "surname", "full_name", "gender",
		"birth_date", "birth_place", "death_date", "death_place",
		"notes", "version", "updated_at",
	}

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypePersons,
		Fields:     allFields,
	})

	require.NoError(t, err)
	assert.Equal(t, 1, result.PersonsExported)

	// Parse and verify
	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 2)

	// Check all values are present
	row := records[1]
	assert.Equal(t, person.ID.String(), row[0]) // id
	assert.Equal(t, "John", row[1])             // given_name
	assert.Equal(t, "Doe", row[2])              // surname
	assert.Equal(t, "John Doe", row[3])         // full_name
	assert.Equal(t, "male", row[4])             // gender
	assert.Equal(t, "15 JAN 1850", row[5])      // birth_date
	assert.Equal(t, "Springfield, IL", row[6])  // birth_place
	assert.Equal(t, "20 MAR 1920", row[7])      // death_date
	assert.Equal(t, "Chicago, IL", row[8])      // death_place
	assert.Equal(t, "Test notes", row[9])       // notes
	assert.Equal(t, "5", row[10])               // version
	assert.NotEmpty(t, row[11])                 // updated_at
}

func TestCSVExporter_AllFamilyFieldValues(t *testing.T) {
	store := setupTestStore(t)
	now := time.Now()

	// Create persons
	person1 := repository.PersonReadModel{
		ID:        uuid.New(),
		GivenName: "John",
		Surname:   "Doe",
		FullName:  "John Doe",
		Version:   1,
		UpdatedAt: now,
	}
	person2 := repository.PersonReadModel{
		ID:        uuid.New(),
		GivenName: "Jane",
		Surname:   "Smith",
		FullName:  "Jane Smith",
		Version:   1,
		UpdatedAt: now,
	}
	err := store.SavePerson(context.Background(), domain.MainBranchID, &person1)
	require.NoError(t, err)
	err = store.SavePerson(context.Background(), domain.MainBranchID, &person2)
	require.NoError(t, err)

	// Create family with all fields populated
	family := repository.FamilyReadModel{
		ID:                uuid.New(),
		Partner1ID:        &person1.ID,
		Partner1GivenName: person1.GivenName,
		Partner1Surname:   person1.Surname,
		Partner2ID:        &person2.ID,
		Partner2GivenName: person2.GivenName,
		Partner2Surname:   person2.Surname,
		RelationshipType:  domain.RelationMarriage,
		MarriageDateRaw:   "10 JUN 1875",
		MarriagePlace:     "Springfield, IL",
		ChildCount:        3,
		Version:           2,
		UpdatedAt:         now,
	}
	err = store.SaveFamily(context.Background(), domain.MainBranchID, &family)
	require.NoError(t, err)

	exp := exporter.NewDataExporter(store)

	// Test all available family fields
	allFields := []string{
		"id", "partner1_id", "partner1_given_name", "partner1_surname",
		"partner2_id", "partner2_given_name", "partner2_surname",
		"relationship_type", "marriage_date", "marriage_place", "child_count",
		"version", "updated_at",
	}

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeFamilies,
		Fields:     allFields,
	})

	require.NoError(t, err)
	assert.Equal(t, 1, result.FamiliesExported)

	// Parse and verify
	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 2)

	// Check all values are present
	row := records[1]
	assert.Equal(t, family.ID.String(), row[0])  // id
	assert.Equal(t, person1.ID.String(), row[1]) // partner1_id
	assert.Equal(t, "John", row[2])              // partner1_given_name
	assert.Equal(t, "Doe", row[3])               // partner1_surname
	assert.Equal(t, person2.ID.String(), row[4]) // partner2_id
	assert.Equal(t, "Jane", row[5])              // partner2_given_name
	assert.Equal(t, "Smith", row[6])             // partner2_surname
	assert.Equal(t, "marriage", row[7])          // relationship_type
	assert.Equal(t, "10 JUN 1875", row[8])       // marriage_date
	assert.Equal(t, "Springfield, IL", row[9])   // marriage_place
	assert.Equal(t, "3", row[10])                // child_count
	assert.Equal(t, "2", row[11])                // version
	assert.NotEmpty(t, row[12])                  // updated_at
}

// A family's notes, marriage notes and marriage TYPE are valid CSV fields;
// a family without them gets empty cells (#1350).
func TestCSVExporter_FamilyNotesFields(t *testing.T) {
	store := setupTestStore(t)
	ctx := context.Background()

	withNotes := repository.FamilyReadModel{
		ID:                 uuid.New(),
		Partner1GivenName:  "Ann",
		Notes:              "Lived on the farm" + domain.NoteSeparator + "Moved in 1890",
		MarriageNotes:      "Married at the town hall",
		MarriageTypeDetail: "Civil",
		Version:            1,
	}
	withoutNotes := repository.FamilyReadModel{ID: uuid.New(), Partner1GivenName: "Bob", Version: 1}
	require.NoError(t, store.SaveFamily(ctx, domain.MainBranchID, &withNotes))
	require.NoError(t, store.SaveFamily(ctx, domain.MainBranchID, &withoutNotes))

	fields := []string{"id", "notes", "marriage_notes", "marriage_type_detail"}
	var buf bytes.Buffer
	_, err := exporter.NewDataExporter(store).Export(ctx, &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeFamilies,
		Fields:     fields,
	})
	require.NoError(t, err)

	records, err := csv.NewReader(strings.NewReader(buf.String())).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 3)
	assert.Equal(t, fields, records[0])

	rows := map[string][]string{}
	for _, row := range records[1:] {
		rows[row[0]] = row[1:]
	}
	// Several notes are written as one text, separated by a blank line (#1859).
	assert.Equal(t, []string{"Lived on the farm\n\nMoved in 1890", "Married at the town hall", "Civil"}, rows[withNotes.ID.String()])
	assert.Equal(t, []string{"", "", ""}, rows[withoutNotes.ID.String()])
}

func TestCSVExporter_FamilyWithNilPartners(t *testing.T) {
	store := setupTestStore(t)
	now := time.Now()

	// Create family with no partners
	family := repository.FamilyReadModel{
		ID:               uuid.New(),
		RelationshipType: domain.RelationUnknown,
		Version:          1,
		UpdatedAt:        now,
	}
	err := store.SaveFamily(context.Background(), domain.MainBranchID, &family)
	require.NoError(t, err)

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	_, err = exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeFamilies,
		Fields:     []string{"id", "partner1_id", "partner2_id"},
	})

	require.NoError(t, err)

	// Parse and verify empty values for nil partners
	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 2)

	row := records[1]
	assert.Equal(t, family.ID.String(), row[0]) // id
	assert.Empty(t, row[1])                     // partner1_id (nil)
	assert.Empty(t, row[2])                     // partner2_id (nil)
}

// Deterministic Output Tests

func TestJSONExporter_DeterministicOutput(t *testing.T) {
	store := setupTestStore(t)

	// Create multiple persons (order added shouldn't matter)
	_ = createTestPerson(t, store, "Zoe", "Adams", domain.GenderFemale)
	_ = createTestPerson(t, store, "Alice", "Williams", domain.GenderFemale)
	_ = createTestPerson(t, store, "Bob", "Johnson", domain.GenderMale)

	exp := exporter.NewDataExporter(store)

	// Export twice
	var buf1, buf2 bytes.Buffer
	_, err := exp.Export(context.Background(), &buf1, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypePersons,
	})
	require.NoError(t, err)

	_, err = exp.Export(context.Background(), &buf2, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypePersons,
	})
	require.NoError(t, err)

	// Output should be identical (sorted by ID)
	assert.Equal(t, buf1.String(), buf2.String())
}

func TestCSVExporter_DeterministicOutput(t *testing.T) {
	store := setupTestStore(t)

	// Create multiple persons
	_ = createTestPerson(t, store, "Zoe", "Adams", domain.GenderFemale)
	_ = createTestPerson(t, store, "Alice", "Williams", domain.GenderFemale)
	_ = createTestPerson(t, store, "Bob", "Johnson", domain.GenderMale)

	exp := exporter.NewDataExporter(store)

	// Export twice
	var buf1, buf2 bytes.Buffer
	_, err := exp.Export(context.Background(), &buf1, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypePersons,
	})
	require.NoError(t, err)

	_, err = exp.Export(context.Background(), &buf2, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypePersons,
	})
	require.NoError(t, err)

	// Output should be identical (sorted by ID)
	assert.Equal(t, buf1.String(), buf2.String())
}

// Bytes Written Tests

func TestExporter_BytesWrittenAccurate(t *testing.T) {
	store := setupTestStore(t)
	_ = createTestPerson(t, store, "John", "Doe", domain.GenderMale)

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypePersons,
	})

	require.NoError(t, err)
	assert.Equal(t, int64(buf.Len()), result.BytesWritten)
}

// Sources Export Tests

func createTestSource(t *testing.T, store *memory.ReadModelStore, title, author string) repository.SourceReadModel {
	t.Helper()
	now := time.Now()
	source := repository.SourceReadModel{
		ID:             uuid.New(),
		SourceType:     domain.SourceBook,
		Title:          title,
		Author:         author,
		Publisher:      "Test Publisher",
		PublishDateRaw: "1995",
		URL:            "https://example.com/source",
		RepositoryName: "Library of Congress",
		CollectionName: "US Census",
		CallNumber:     "ABC-123",
		Notes:          "Test notes",
		CitationCount:  5,
		Version:        1,
		UpdatedAt:      now,
	}
	err := store.SaveSource(context.Background(), domain.MainBranchID, &source)
	require.NoError(t, err)
	return source
}

func createTestCitation(t *testing.T, store *memory.ReadModelStore, source *repository.SourceReadModel, factOwnerID uuid.UUID) repository.CitationReadModel {
	t.Helper()
	now := time.Now()
	citation := repository.CitationReadModel{
		ID:            uuid.New(),
		SourceID:      source.ID,
		SourceTitle:   source.Title,
		FactType:      domain.FactPersonBirth,
		FactOwnerID:   factOwnerID,
		Page:          "p. 42",
		Volume:        "Vol 1",
		SourceQuality: domain.SourceOriginal,
		InformantType: domain.InformantPrimary,
		EvidenceType:  domain.EvidenceDirect,
		QuotedText:    "Born on this date",
		Analysis:      "This appears reliable",
		Version:       1,
		CreatedAt:     now,
	}
	err := store.SaveCitation(context.Background(), domain.MainBranchID, &citation)
	require.NoError(t, err)
	return citation
}

func createTestEvent(t *testing.T, store *memory.ReadModelStore, ownerType string, ownerID uuid.UUID) repository.EventReadModel {
	t.Helper()
	now := time.Now()
	event := repository.EventReadModel{
		ID:             uuid.New(),
		OwnerType:      ownerType,
		OwnerID:        ownerID,
		FactType:       domain.FactPersonOccupation,
		TypeDetail:     "Seasonal",
		DateRaw:        "1890",
		Place:          "Springfield, IL",
		Description:    "Worked as a farmer",
		Cause:          "",
		Age:            "25",
		ResearchStatus: domain.ResearchStatusCertain,
		Version:        1,
		CreatedAt:      now,
	}
	err := store.SaveEvent(context.Background(), domain.MainBranchID, &event)
	require.NoError(t, err)
	return event
}

func createTestAttribute(t *testing.T, store *memory.ReadModelStore, personID uuid.UUID) repository.AttributeReadModel {
	t.Helper()
	now := time.Now()
	attr := repository.AttributeReadModel{
		ID:        uuid.New(),
		PersonID:  personID,
		FactType:  domain.FactPersonOccupation,
		Value:     "Farmer",
		DateRaw:   "1890",
		Place:     "Springfield, IL",
		Version:   1,
		CreatedAt: now,
	}
	err := store.SaveAttribute(context.Background(), domain.MainBranchID, &attr)
	require.NoError(t, err)
	return attr
}

func TestJSONExporter_ExportSources_Empty(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypeSources,
	})

	require.NoError(t, err)
	assert.Equal(t, 0, result.SourcesExported)

	var data []repository.SourceReadModel
	err = json.Unmarshal(buf.Bytes(), &data)
	require.NoError(t, err)
	assert.Empty(t, data)
}

func TestJSONExporter_ExportSources_WithData(t *testing.T) {
	store := setupTestStore(t)

	_ = createTestSource(t, store, "Family History Book", "John Author")
	_ = createTestSource(t, store, "Census Records", "Jane Compiler")

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypeSources,
	})

	require.NoError(t, err)
	assert.Equal(t, 2, result.SourcesExported)

	var data []repository.SourceReadModel
	err = json.Unmarshal(buf.Bytes(), &data)
	require.NoError(t, err)
	assert.Len(t, data, 2)
}

func TestJSONExporter_ExportCitations_Empty(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypeCitations,
	})

	require.NoError(t, err)
	assert.Equal(t, 0, result.CitationsExported)

	var data []repository.CitationReadModel
	err = json.Unmarshal(buf.Bytes(), &data)
	require.NoError(t, err)
	assert.Empty(t, data)
}

func TestJSONExporter_ExportCitations_WithData(t *testing.T) {
	store := setupTestStore(t)

	source := createTestSource(t, store, "Family History", "Author")
	person := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	_ = createTestCitation(t, store, &source, person.ID)

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypeCitations,
	})

	require.NoError(t, err)
	assert.Equal(t, 1, result.CitationsExported)

	var data []repository.CitationReadModel
	err = json.Unmarshal(buf.Bytes(), &data)
	require.NoError(t, err)
	assert.Len(t, data, 1)
}

// A citation of one life event or attribute names it in the JSON export (#1301).
func TestJSONExporter_ExportCitations_FactID(t *testing.T) {
	store := setupTestStore(t)
	source := createTestSource(t, store, "Census", "Author")
	person := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	factID := uuid.New()
	citation := createTestCitation(t, store, &source, person.ID)
	citation.FactID = &factID
	require.NoError(t, store.SaveCitation(context.Background(), domain.MainBranchID, &citation))
	_ = createTestCitation(t, store, &source, person.ID) // cites the whole fact

	var buf bytes.Buffer
	_, err := exporter.NewDataExporter(store).Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypeCitations,
	})
	require.NoError(t, err)

	var data []map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &data))
	require.Len(t, data, 2)
	byID := map[string]map[string]any{}
	for _, c := range data {
		byID[c["id"].(string)] = c
	}
	assert.Equal(t, factID.String(), byID[citation.ID.String()]["fact_id"])
	for id, c := range byID {
		if id != citation.ID.String() {
			assert.NotContains(t, c, "fact_id", "a whole-fact citation has no fact_id")
		}
	}
}

func TestJSONExporter_ExportEvents_Empty(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypeEvents,
	})

	require.NoError(t, err)
	assert.Equal(t, 0, result.EventsExported)

	var data []repository.EventReadModel
	err = json.Unmarshal(buf.Bytes(), &data)
	require.NoError(t, err)
	assert.Empty(t, data)
}

func TestJSONExporter_ExportEvents_WithData(t *testing.T) {
	store := setupTestStore(t)

	person := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	_ = createTestEvent(t, store, "person", person.ID)

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypeEvents,
	})

	require.NoError(t, err)
	assert.Equal(t, 1, result.EventsExported)

	var data []repository.EventReadModel
	err = json.Unmarshal(buf.Bytes(), &data)
	require.NoError(t, err)
	assert.Len(t, data, 1)
}

func TestJSONExporter_ExportAttributes_Empty(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypeAttributes,
	})

	require.NoError(t, err)
	assert.Equal(t, 0, result.AttributesExported)

	var data []repository.AttributeReadModel
	err = json.Unmarshal(buf.Bytes(), &data)
	require.NoError(t, err)
	assert.Empty(t, data)
}

func TestJSONExporter_ExportAttributes_WithData(t *testing.T) {
	store := setupTestStore(t)

	person := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	_ = createTestAttribute(t, store, person.ID)

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypeAttributes,
	})

	require.NoError(t, err)
	assert.Equal(t, 1, result.AttributesExported)

	var data []repository.AttributeReadModel
	err = json.Unmarshal(buf.Bytes(), &data)
	require.NoError(t, err)
	assert.Len(t, data, 1)
}

// CSV Sources Export Tests

func TestCSVExporter_ExportSources_Empty(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeSources,
	})

	require.NoError(t, err)
	assert.Equal(t, 0, result.SourcesExported)

	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 1) // Headers only
	assert.Equal(t, exporter.DefaultSourceFields, records[0])
}

func TestCSVExporter_ExportSources_WithData(t *testing.T) {
	store := setupTestStore(t)

	_ = createTestSource(t, store, "Family History Book", "John Author")
	_ = createTestSource(t, store, "Census Records", "Jane Compiler")

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeSources,
	})

	require.NoError(t, err)
	assert.Equal(t, 2, result.SourcesExported)

	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 3) // Header + 2 data rows

	allData := buf.String()
	assert.Contains(t, allData, "Family History Book")
	assert.Contains(t, allData, "Census Records")
}

func TestCSVExporter_ExportSources_CustomFields(t *testing.T) {
	store := setupTestStore(t)

	_ = createTestSource(t, store, "Test Source", "Test Author")

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	customFields := []string{"id", "title", "author", "publisher"}
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeSources,
		Fields:     customFields,
	})

	require.NoError(t, err)
	assert.Equal(t, 1, result.SourcesExported)

	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 2)
	assert.Equal(t, customFields, records[0])
	assert.Len(t, records[1], 4)
}

func TestCSVExporter_ExportSources_InvalidField(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	_, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeSources,
		Fields:     []string{"id", "invalid_field"},
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid fields")
}

func TestCSVExporter_ExportSources_AllFields(t *testing.T) {
	store := setupTestStore(t)

	source := createTestSource(t, store, "Complete Source", "Full Author")

	exp := exporter.NewDataExporter(store)

	allFields := []string{
		"id", "source_type", "title", "author", "publisher",
		"publish_date", "url", "repository_name", "collection_name",
		"call_number", "notes", "citation_count", "version", "updated_at",
	}

	var buf bytes.Buffer
	_, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeSources,
		Fields:     allFields,
	})

	require.NoError(t, err)

	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 2)

	row := records[1]
	assert.Equal(t, source.ID.String(), row[0])
	assert.Equal(t, "book", row[1])
	assert.Equal(t, "Complete Source", row[2])
	assert.Equal(t, "Full Author", row[3])
	assert.Equal(t, "Test Publisher", row[4])
	assert.Equal(t, "1995", row[5])
	assert.Equal(t, "https://example.com/source", row[6])
	assert.Equal(t, "Library of Congress", row[7])
	assert.Equal(t, "US Census", row[8])
	assert.Equal(t, "ABC-123", row[9])
	assert.Equal(t, "Test notes", row[10])
	assert.Equal(t, "5", row[11])
}

// CSV Citations Export Tests

func TestCSVExporter_ExportCitations_Empty(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeCitations,
	})

	require.NoError(t, err)
	assert.Equal(t, 0, result.CitationsExported)

	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 1)
	assert.Equal(t, exporter.DefaultCitationFields, records[0])
}

func TestCSVExporter_ExportCitations_WithData(t *testing.T) {
	store := setupTestStore(t)

	source := createTestSource(t, store, "Family History", "Author")
	person := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	_ = createTestCitation(t, store, &source, person.ID)

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeCitations,
	})

	require.NoError(t, err)
	assert.Equal(t, 1, result.CitationsExported)

	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 2)

	allData := buf.String()
	assert.Contains(t, allData, "Family History")
	assert.Contains(t, allData, "p. 42")
}

func TestCSVExporter_ExportCitations_CustomFields(t *testing.T) {
	store := setupTestStore(t)

	source := createTestSource(t, store, "Source", "Author")
	person := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	_ = createTestCitation(t, store, &source, person.ID)

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	customFields := []string{"id", "source_title", "page", "volume"}
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeCitations,
		Fields:     customFields,
	})

	require.NoError(t, err)
	assert.Equal(t, 1, result.CitationsExported)

	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Equal(t, customFields, records[0])
	assert.Len(t, records[1], 4)
}

// fact_id is a default CSV citation field: the cited life event or attribute,
// empty for a citation of the whole fact (#1301).
func TestCSVExporter_ExportCitations_FactID(t *testing.T) {
	store := setupTestStore(t)
	source := createTestSource(t, store, "Census", "Author")
	person := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	factID := uuid.New()
	citation := createTestCitation(t, store, &source, person.ID)
	citation.FactID = &factID
	require.NoError(t, store.SaveCitation(context.Background(), domain.MainBranchID, &citation))
	whole := createTestCitation(t, store, &source, person.ID)

	var buf bytes.Buffer
	_, err := exporter.NewDataExporter(store).Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeCitations,
	})
	require.NoError(t, err)

	records, err := csv.NewReader(strings.NewReader(buf.String())).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 3)
	col := slices.Index(records[0], "fact_id")
	require.NotEqual(t, -1, col, "fact_id is a default field; header = %v", records[0])
	byID := map[string]string{}
	for _, row := range records[1:] {
		byID[row[0]] = row[col]
	}
	assert.Equal(t, factID.String(), byID[citation.ID.String()])
	assert.Empty(t, byID[whole.ID.String()])
}

func TestCSVExporter_ExportCitations_InvalidField(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	_, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeCitations,
		Fields:     []string{"id", "bad_field"},
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid fields")
}

func TestCSVExporter_ExportCitations_AllFields(t *testing.T) {
	store := setupTestStore(t)

	source := createTestSource(t, store, "Source Title", "Author")
	person := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	citation := createTestCitation(t, store, &source, person.ID)

	exp := exporter.NewDataExporter(store)

	allFields := []string{
		"id", "source_id", "source_title", "fact_type", "fact_owner_id",
		"page", "volume", "source_quality", "informant_type", "evidence_type",
		"quoted_text", "analysis", "version", "created_at",
	}

	var buf bytes.Buffer
	_, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeCitations,
		Fields:     allFields,
	})

	require.NoError(t, err)

	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 2)

	row := records[1]
	assert.Equal(t, citation.ID.String(), row[0])
	assert.Equal(t, source.ID.String(), row[1])
	assert.Equal(t, "Source Title", row[2])
	assert.Equal(t, "person_birth", row[3])
	assert.Equal(t, person.ID.String(), row[4])
	assert.Equal(t, "p. 42", row[5])
	assert.Equal(t, "Vol 1", row[6])
	assert.Equal(t, "original", row[7])
	assert.Equal(t, "primary", row[8])
	assert.Equal(t, "direct", row[9])
	assert.Equal(t, "Born on this date", row[10])
	assert.Equal(t, "This appears reliable", row[11])
}

// CSV Events Export Tests

func TestCSVExporter_ExportEvents_Empty(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeEvents,
	})

	require.NoError(t, err)
	assert.Equal(t, 0, result.EventsExported)

	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 1)
	assert.Equal(t, exporter.DefaultEventFields, records[0])
}

func TestCSVExporter_ExportEvents_WithData(t *testing.T) {
	store := setupTestStore(t)

	person := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	_ = createTestEvent(t, store, "person", person.ID)

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeEvents,
	})

	require.NoError(t, err)
	assert.Equal(t, 1, result.EventsExported)

	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 2)

	allData := buf.String()
	assert.Contains(t, allData, "person")
	assert.Contains(t, allData, "Springfield, IL")
}

func TestCSVExporter_ExportEvents_CustomFields(t *testing.T) {
	store := setupTestStore(t)

	person := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	_ = createTestEvent(t, store, "person", person.ID)

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	customFields := []string{"id", "owner_type", "fact_type", "place"}
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeEvents,
		Fields:     customFields,
	})

	require.NoError(t, err)
	assert.Equal(t, 1, result.EventsExported)

	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Equal(t, customFields, records[0])
	assert.Len(t, records[1], 4)
}

func TestCSVExporter_ExportEvents_InvalidField(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	_, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeEvents,
		Fields:     []string{"id", "nonexistent"},
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid fields")
}

func TestCSVExporter_ExportEvents_AllFields(t *testing.T) {
	store := setupTestStore(t)

	person := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	event := createTestEvent(t, store, "person", person.ID)

	exp := exporter.NewDataExporter(store)

	allFields := []string{
		"id", "owner_type", "owner_id", "fact_type", "date", "place",
		"description", "cause", "age", "research_status", "version", "created_at",
		"type_detail",
	}

	var buf bytes.Buffer
	_, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeEvents,
		Fields:     allFields,
	})

	require.NoError(t, err)

	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 2)

	row := records[1]
	assert.Equal(t, event.ID.String(), row[0])
	assert.Equal(t, "person", row[1])
	assert.Equal(t, person.ID.String(), row[2])
	assert.Equal(t, "person_occupation", row[3])
	assert.Equal(t, "1890", row[4])
	assert.Equal(t, "Springfield, IL", row[5])
	assert.Equal(t, "Worked as a farmer", row[6])
	assert.Equal(t, "", row[7]) // cause
	assert.Equal(t, "25", row[8])
	assert.Equal(t, "certain", row[9])
	assert.Equal(t, "Seasonal", row[12])
}

// CSV Attributes Export Tests

func TestCSVExporter_ExportAttributes_Empty(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeAttributes,
	})

	require.NoError(t, err)
	assert.Equal(t, 0, result.AttributesExported)

	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 1)
	assert.Equal(t, exporter.DefaultAttributeFields, records[0])
}

func TestCSVExporter_ExportAttributes_WithData(t *testing.T) {
	store := setupTestStore(t)

	person := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	_ = createTestAttribute(t, store, person.ID)

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeAttributes,
	})

	require.NoError(t, err)
	assert.Equal(t, 1, result.AttributesExported)

	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 2)

	allData := buf.String()
	assert.Contains(t, allData, "Farmer")
	assert.Contains(t, allData, "Springfield, IL")
}

func TestCSVExporter_ExportAttributes_CustomFields(t *testing.T) {
	store := setupTestStore(t)

	person := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	_ = createTestAttribute(t, store, person.ID)

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	customFields := []string{"id", "person_id", "fact_type", "value"}
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeAttributes,
		Fields:     customFields,
	})

	require.NoError(t, err)
	assert.Equal(t, 1, result.AttributesExported)

	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Equal(t, customFields, records[0])
	assert.Len(t, records[1], 4)
}

func TestCSVExporter_ExportAttributes_InvalidField(t *testing.T) {
	store := setupTestStore(t)
	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	_, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeAttributes,
		Fields:     []string{"id", "wrong_field"},
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid fields")
}

func TestCSVExporter_ExportAttributes_AllFields(t *testing.T) {
	store := setupTestStore(t)

	person := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	attr := createTestAttribute(t, store, person.ID)

	exp := exporter.NewDataExporter(store)

	allFields := []string{
		"id", "person_id", "fact_type", "value", "date", "place", "version", "created_at",
	}

	var buf bytes.Buffer
	_, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: exporter.EntityTypeAttributes,
		Fields:     allFields,
	})

	require.NoError(t, err)

	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	assert.Len(t, records, 2)

	row := records[1]
	assert.Equal(t, attr.ID.String(), row[0])
	assert.Equal(t, person.ID.String(), row[1])
	assert.Equal(t, "person_occupation", row[2])
	assert.Equal(t, "Farmer", row[3])
	assert.Equal(t, "1890", row[4])
	assert.Equal(t, "Springfield, IL", row[5])
}

// Tree Export with All Entity Types Tests

func TestJSONExporter_ExportTree_WithAllEntities(t *testing.T) {
	store := setupTestStore(t)

	// Create test data
	person := createTestPerson(t, store, "John", "Doe", domain.GenderMale)
	person2 := createTestPerson(t, store, "Jane", "Smith", domain.GenderFemale)
	_ = createTestFamily(t, store, &person, &person2)
	source := createTestSource(t, store, "Family History", "Author")
	_ = createTestCitation(t, store, &source, person.ID)
	_ = createTestEvent(t, store, "person", person.ID)
	_ = createTestAttribute(t, store, person.ID)

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypeAll,
	})

	require.NoError(t, err)
	assert.Equal(t, 2, result.PersonsExported)
	assert.Equal(t, 1, result.FamiliesExported)
	assert.Equal(t, 1, result.SourcesExported)
	assert.Equal(t, 1, result.CitationsExported)
	assert.Equal(t, 1, result.EventsExported)
	assert.Equal(t, 1, result.AttributesExported)

	var data exporter.TreeExport
	err = json.Unmarshal(buf.Bytes(), &data)
	require.NoError(t, err)
	assert.Len(t, data.Persons, 2)
	assert.Len(t, data.Families, 1)
	assert.Len(t, data.Sources, 1)
	assert.Len(t, data.Citations, 1)
	assert.Len(t, data.Events, 1)
	assert.Len(t, data.Attributes, 1)
}

// Multiple Entities Tests

func TestExporter_MultiplePersonsAndFamilies(t *testing.T) {
	store := setupTestStore(t)

	// Create a family tree
	grandpa := createTestPerson(t, store, "Grandpa", "Smith", domain.GenderMale)
	grandma := createTestPerson(t, store, "Grandma", "Jones", domain.GenderFemale)
	dad := createTestPerson(t, store, "Dad", "Smith", domain.GenderMale)
	mom := createTestPerson(t, store, "Mom", "Brown", domain.GenderFemale)
	child := createTestPerson(t, store, "Child", "Smith", domain.GenderMale)

	grandparentsFamily := createTestFamily(t, store, &grandpa, &grandma)
	parentsFamily := createTestFamily(t, store, &dad, &mom)
	_, _, _ = grandparentsFamily, parentsFamily, child

	exp := exporter.NewDataExporter(store)

	var buf bytes.Buffer
	result, err := exp.Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypeAll,
	})

	require.NoError(t, err)
	assert.Equal(t, 5, result.PersonsExported)
	assert.Equal(t, 2, result.FamiliesExported)

	// Verify JSON structure
	var data exporter.TreeExport
	err = json.Unmarshal(buf.Bytes(), &data)
	require.NoError(t, err)
	assert.Len(t, data.Persons, 5)
	assert.Len(t, data.Families, 2)
}

// A BC sort date (#1065) has a negative year, which time.Time cannot encode
// as JSON; the export must still succeed and keep the raw date.
func TestJSONExporter_ExportTree_BCSortDate(t *testing.T) {
	store := setupTestStore(t)
	gd := domain.ParseGenDate("15 MAR 44 BC")
	bc := gd.SortDate()
	person := repository.PersonReadModel{
		ID:            uuid.New(),
		GivenName:     "Gaius",
		Surname:       "Caesar",
		FullName:      "Gaius Caesar",
		BirthDateRaw:  "15 MAR 44 BC",
		BirthDateSort: &bc,
		Version:       1,
		UpdatedAt:     time.Now(),
	}
	require.NoError(t, store.SavePerson(context.Background(), domain.MainBranchID, &person))

	var buf bytes.Buffer
	result, err := exporter.NewDataExporter(store).Export(context.Background(), &buf, exporter.ExportOptions{
		Format:     exporter.FormatJSON,
		EntityType: exporter.EntityTypeAll,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, result.PersonsExported)

	var data exporter.TreeExport
	require.NoError(t, json.Unmarshal(buf.Bytes(), &data))
	require.Len(t, data.Persons, 1)
	assert.Equal(t, "15 MAR 44 BC", data.Persons[0].BirthDateRaw)
}

// TestJSONExport_CoordinateOrigins: the JSON export writes each coordinate
// pair's origin as read, so a pair stored with none exports as imported, on
// persons, families, life events and attributes alike (#1563).
func TestJSONExport_CoordinateOrigins(t *testing.T) {
	ctx := context.Background()
	store := setupTestStore(t)
	lat, long := "N42.3601", "W71.0589"
	geocoded := &domain.CoordinateOrigin{Source: domain.CoordinateGeocoded, Provider: "Nominatim", Precision: domain.MatchPartial}

	person := createTestPerson(t, store, "Ada", "Origin", domain.GenderFemale)
	person.BirthPlaceLat, person.BirthPlaceLong = &lat, &long
	person.DeathPlaceLat, person.DeathPlaceLong, person.DeathPlaceOrigin = &lat, &long, geocoded
	require.NoError(t, store.SavePerson(ctx, domain.MainBranchID, &person))
	family := createTestFamily(t, store, &person, nil)
	family.MarriagePlaceLat, family.MarriagePlaceLong = &lat, &long
	require.NoError(t, store.SaveFamily(ctx, domain.MainBranchID, &family))
	event := repository.EventReadModel{ID: uuid.New(), OwnerType: "person", OwnerID: person.ID, FactType: domain.FactPersonResidence,
		Place: "Boston", PlaceLat: &lat, PlaceLong: &long, Version: 1}
	require.NoError(t, store.SaveEvent(ctx, domain.MainBranchID, &event))
	attribute := repository.AttributeReadModel{ID: uuid.New(), PersonID: person.ID, FactType: domain.FactPersonOccupation,
		Value: "Clerk", Place: "Boston", PlaceLat: &lat, PlaceLong: &long, Version: 1}
	require.NoError(t, store.SaveAttribute(ctx, domain.MainBranchID, &attribute))

	var buf bytes.Buffer
	_, err := exporter.NewDataExporter(store).Export(ctx, &buf, exporter.ExportOptions{Format: exporter.FormatJSON, EntityType: exporter.EntityTypeAll})
	require.NoError(t, err)
	var data exporter.TreeExport
	require.NoError(t, json.Unmarshal(buf.Bytes(), &data))

	imported := &domain.CoordinateOrigin{Source: domain.CoordinateImported}
	require.Len(t, data.Persons, 1)
	assert.Equal(t, imported, data.Persons[0].BirthPlaceOrigin)
	assert.Equal(t, geocoded, data.Persons[0].DeathPlaceOrigin)
	require.Len(t, data.Families, 1)
	assert.Equal(t, imported, data.Families[0].MarriagePlaceOrigin)
	require.Len(t, data.Events, 1)
	assert.Equal(t, imported, data.Events[0].PlaceOrigin)
	require.Len(t, data.Attributes, 1)
	assert.Equal(t, imported, data.Attributes[0].PlaceOrigin)

	// The single-entity exports carry it too.
	for entity, key := range map[exporter.EntityType]string{
		exporter.EntityTypePersons: "birth_place_origin", exporter.EntityTypeFamilies: "marriage_place_origin",
		exporter.EntityTypeEvents: "place_origin", exporter.EntityTypeAttributes: "place_origin",
	} {
		buf.Reset()
		_, err := exporter.NewDataExporter(store).Export(ctx, &buf, exporter.ExportOptions{Format: exporter.FormatJSON, EntityType: entity})
		require.NoError(t, err)
		var rows []map[string]any
		require.NoError(t, json.Unmarshal(buf.Bytes(), &rows))
		require.Len(t, rows, 1, entity)
		assert.Equal(t, map[string]any{"source": "imported"}, rows[0][key], entity)
	}
}

// The JSON exports and the citation CSV give every notes field as one text,
// its notes separated by a blank line, so no domain.NoteSeparator leaks into
// them (#1859).
func TestExport_NotesFieldsWithoutSeparator(t *testing.T) {
	store := setupTestStore(t)
	ctx := context.Background()
	several := "First." + domain.NoteSeparator + "Second."
	person := repository.PersonReadModel{ID: uuid.New(), GivenName: "Ann", Notes: several, BirthNotes: several, DeathNotes: several, Version: 1}
	family := repository.FamilyReadModel{ID: uuid.New(), Notes: several, MarriageNotes: several, Version: 1}
	source := repository.SourceReadModel{ID: uuid.New(), Title: "Census", Notes: several, Version: 1}
	citation := repository.CitationReadModel{ID: uuid.New(), SourceID: source.ID, Analysis: several, Version: 1}
	event := repository.EventReadModel{ID: uuid.New(), OwnerID: person.ID, Notes: several, Version: 1}
	attribute := repository.AttributeReadModel{ID: uuid.New(), PersonID: person.ID, Notes: several, Version: 1}
	require.NoError(t, store.SavePerson(ctx, domain.MainBranchID, &person))
	require.NoError(t, store.SaveFamily(ctx, domain.MainBranchID, &family))
	require.NoError(t, store.SaveSource(ctx, domain.MainBranchID, &source))
	require.NoError(t, store.SaveCitation(ctx, domain.MainBranchID, &citation))
	require.NoError(t, store.SaveEvent(ctx, domain.MainBranchID, &event))
	require.NoError(t, store.SaveAttribute(ctx, domain.MainBranchID, &attribute))

	exp := exporter.NewDataExporter(store)
	export := func(opts exporter.ExportOptions) string {
		t.Helper()
		var buf bytes.Buffer
		_, err := exp.Export(ctx, &buf, opts)
		require.NoError(t, err)
		return buf.String()
	}
	for _, entity := range []exporter.EntityType{
		exporter.EntityTypeAll, exporter.EntityTypePersons, exporter.EntityTypeFamilies, exporter.EntityTypeSources,
		exporter.EntityTypeCitations, exporter.EntityTypeEvents, exporter.EntityTypeAttributes,
	} {
		out := export(exporter.ExportOptions{Format: exporter.FormatJSON, EntityType: entity})
		assert.NotContains(t, out, `\u001e`, "JSON %s export", entity)
		assert.Contains(t, out, `"First.\n\nSecond."`, "JSON %s export", entity)
	}

	records, err := csv.NewReader(strings.NewReader(export(exporter.ExportOptions{
		Format: exporter.FormatCSV, EntityType: exporter.EntityTypeCitations, Fields: []string{"analysis"},
	}))).ReadAll()
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"analysis"}, {"First.\n\nSecond."}}, records)
}
