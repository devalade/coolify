package main

import (
	"context"
	"database/sql"
	"fmt"
	"sort"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// Table is one Postgres table with its columns in ordinal order.
type Table struct {
	Name    string
	Columns []Column
}

// Column is one column of a Postgres table. Type is the Postgres udt name,
// such as int8, varchar, timestamptz, or jsonb.
type Column struct {
	Name     string
	Type     string
	Nullable bool
	Default  bool
}

// LoadFromDSN reads the columns of every base table in schemaName from a live
// Postgres database.
func LoadFromDSN(ctx context.Context, dsn string, schemaName string) ([]Table, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}
	defer db.Close()

	if err := db.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("connect postgres: %w", err)
	}

	const query = `
		SELECT c.table_name, c.column_name, c.udt_name,
		       c.is_nullable = 'YES', c.column_default IS NOT NULL
		FROM information_schema.columns AS c
		JOIN information_schema.tables AS t
		  ON t.table_schema = c.table_schema AND t.table_name = c.table_name
		WHERE c.table_schema = $1 AND t.table_type = 'BASE TABLE'
		ORDER BY c.table_name, c.ordinal_position`

	rows, err := db.QueryContext(ctx, query, schemaName)
	if err != nil {
		return nil, fmt.Errorf("read schema %s: %w", schemaName, err)
	}
	defer rows.Close()

	var tables []Table

	for rows.Next() {
		var (
			tableName string
			column    Column
		)
		if err := rows.Scan(&tableName, &column.Name, &column.Type, &column.Nullable, &column.Default); err != nil {
			return nil, fmt.Errorf("scan column: %w", err)
		}

		if len(tables) == 0 || tables[len(tables)-1].Name != tableName {
			tables = append(tables, Table{Name: tableName})
		}
		tables[len(tables)-1].Columns = append(tables[len(tables)-1].Columns, column)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read schema %s: %w", schemaName, err)
	}

	return validateTables(tables)
}

func validateTables(tables []Table) ([]Table, error) {
	if len(tables) == 0 {
		return nil, fmt.Errorf("schema has no tables")
	}

	seen := make(map[string]bool, len(tables))

	for _, table := range tables {
		if table.Name == "" {
			return nil, fmt.Errorf("table with an empty name")
		}
		if seen[table.Name] {
			return nil, fmt.Errorf("table %s appears twice", table.Name)
		}
		if len(table.Columns) == 0 {
			return nil, fmt.Errorf("table %s has no columns", table.Name)
		}
		seen[table.Name] = true
	}

	sorted := make([]Table, len(tables))
	copy(sorted, tables)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	return sorted, nil
}
