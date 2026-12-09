package servertransfer_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"app/internal/servertransfer"
)

// TestE20CoverageHasADecisionForEveryTable is the Go side of
// ServerTransferCoverageTest: a table that the schema has and the transfer
// decision does not name fails here, so a new table cannot be forgotten.
func TestE20CoverageHasADecisionForEveryTable(t *testing.T) {
	tables := e20Schema(t)

	transferred := map[string]bool{}
	for _, entry := range servertransfer.TransferredModels {
		if transferred[entry.Table] {
			t.Errorf("%s is transferred twice", entry.Table)
		}
		transferred[entry.Table] = true
	}

	notTransferred := map[string]bool{}
	for _, entry := range servertransfer.NotTransferredModels {
		if notTransferred[entry.Table] {
			t.Errorf("%s is not transferred twice", entry.Table)
		}
		if transferred[entry.Table] {
			t.Errorf("%s is both transferred and not transferred", entry.Table)
		}
		notTransferred[entry.Table] = true
	}

	for table := range tables {
		if transferred[table] || notTransferred[table] || servertransfer.UntransferredTables[table] != "" {
			continue
		}
		t.Errorf("table %s has no transfer decision: add it to TransferredModels, NotTransferredModels or UntransferredTables", table)
	}

	for _, entry := range servertransfer.TransferredModels {
		if _, ok := tables[entry.Table]; !ok {
			t.Errorf("transferred model %s names table %s, which the schema does not have", entry.Model, entry.Table)
		}
	}
	for _, entry := range servertransfer.NotTransferredModels {
		if _, ok := tables[entry.Table]; !ok {
			t.Errorf("not-transferred model %s names table %s, which the schema does not have", entry.Model, entry.Table)
		}
	}
	for table := range servertransfer.UntransferredTables {
		if _, ok := tables[table]; !ok {
			t.Errorf("untransferred table %s is not in the schema", table)
		}
	}
}

// TestE20NotExportedColumnsExist keeps the column decisions tied to the schema.
func TestE20NotExportedColumnsExist(t *testing.T) {
	tables := e20Schema(t)

	for table, columns := range servertransfer.NotExportedColumns {
		tableColumns, ok := tables[table]
		if !ok {
			t.Errorf("NotExportedColumns names table %s, which the schema does not have", table)
			continue
		}
		for column := range columns {
			if !tableColumns.Has(column) {
				t.Errorf("NotExportedColumns names %s.%s, which the schema does not have", table, column)
			}
		}
	}
}

type e20TableColumns map[string]bool

func (columns e20TableColumns) Has(column string) bool {
	return columns[column]
}

var e20CreateTable = regexp.MustCompile(`CREATE TABLE public\.([a-z_0-9]+) \(`)

// e20Schema reads the table and column names from the PHP schema dump.
func e20Schema(t *testing.T) map[string]e20TableColumns {
	t.Helper()
	raw, err := os.ReadFile("../../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}

	tables := map[string]e20TableColumns{}
	var current e20TableColumns
	for _, line := range strings.Split(string(raw), "\n") {
		if match := e20CreateTable.FindStringSubmatch(line); match != nil {
			current = e20TableColumns{}
			tables[match[1]] = current
			continue
		}
		if current == nil {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == ");" {
			current = nil
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "CONSTRAINT", "PRIMARY", "UNIQUE", "FOREIGN", "CHECK", "EXCLUDE":
			continue
		}
		current[strings.Trim(fields[0], `"`)] = true
	}

	return tables
}
