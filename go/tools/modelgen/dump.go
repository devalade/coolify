package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

var typmod = regexp.MustCompile(`\(\d+(?:,\d+)?\)`)

// LoadSQLDump reads the tables and columns of a pg_dump SQL file. It is the
// offline path for the generator, so the gate runs without a database.
func LoadSQLDump(path string) ([]Table, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	tables, err := parseDump(string(data))
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	return validateTables(tables)
}

func parseDump(dump string) ([]Table, error) {
	var (
		tables  []Table
		current *Table
	)

	for i, raw := range strings.Split(dump, "\n") {
		line := strings.TrimSuffix(raw, "\r")

		if current == nil {
			name, ok := createTableName(line)
			if !ok {
				continue
			}
			tables = append(tables, Table{Name: name})
			current = &tables[len(tables)-1]
			continue
		}

		trimmed := strings.TrimSpace(line)

		switch {
		case strings.HasPrefix(trimmed, ")"):
			current = nil
			continue
		case trimmed == "" || strings.HasPrefix(trimmed, "CONSTRAINT "):
			continue
		}

		column, err := parseDumpColumn(trimmed)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}

		current.Columns = append(current.Columns, column)
	}

	if current != nil {
		return nil, fmt.Errorf("table %s has no closing statement", current.Name)
	}

	return tables, nil
}

func createTableName(line string) (string, bool) {
	const prefix = "CREATE TABLE public."

	rest, ok := strings.CutPrefix(line, prefix)
	if !ok || !strings.HasSuffix(rest, " (") {
		return "", false
	}

	return strings.Trim(strings.TrimSuffix(rest, " ("), `"`), true
}

var columnModifiers = map[string]bool{
	"NOT":        true,
	"NULL":       true,
	"DEFAULT":    true,
	"COLLATE":    true,
	"GENERATED":  true,
	"CHECK":      true,
	"UNIQUE":     true,
	"PRIMARY":    true,
	"REFERENCES": true,
}

func parseDumpColumn(line string) (Column, error) {
	name, rest := splitColumnName(line)
	if name == "" {
		return Column{}, fmt.Errorf("missing column name in %q", line)
	}
	rest = strings.TrimSuffix(rest, ",")

	tokens := strings.Fields(rest)
	end := len(tokens)
	for i, token := range tokens {
		if columnModifiers[token] {
			end = i
			break
		}
	}
	if end == 0 {
		return Column{}, fmt.Errorf("column %s has no type", name)
	}

	return Column{
		Name:     name,
		Type:     normalizeType(strings.Join(tokens[:end], " ")),
		Nullable: !strings.Contains(" "+rest+" ", " NOT NULL "),
		Default:  strings.Contains(" "+rest+" ", " DEFAULT "),
	}, nil
}

func splitColumnName(line string) (string, string) {
	if strings.HasPrefix(line, `"`) {
		end := strings.Index(line[1:], `"`)
		if end < 0 {
			return "", ""
		}

		return line[1 : end+1], strings.TrimSpace(line[end+2:])
	}

	name, rest, _ := strings.Cut(line, " ")

	return name, strings.TrimSpace(rest)
}

func normalizeType(raw string) string {
	clean := typmod.ReplaceAllString(raw, "")

	switch clean {
	case "bigint":
		return "int8"
	case "integer":
		return "int4"
	case "smallint":
		return "int2"
	case "boolean":
		return "bool"
	case "character varying":
		return "varchar"
	case "character":
		return "bpchar"
	case "timestamp without time zone":
		return "timestamp"
	case "timestamp with time zone":
		return "timestamptz"
	case "time without time zone":
		return "time"
	case "time with time zone":
		return "timetz"
	case "double precision":
		return "float8"
	case "real":
		return "float4"
	default:
		return clean
	}
}
