package main

import (
	"fmt"
	"strings"
)

// goType is the Go type of a column field, with the imports it needs.
type goType struct {
	Name    string
	Imports []string
}

var baseGoTypes = map[string]goType{
	"int8":        {Name: "int64"},
	"int4":        {Name: "int32"},
	"int2":        {Name: "int16"},
	"bool":        {Name: "bool"},
	"varchar":     {Name: "string"},
	"bpchar":      {Name: "string"},
	"text":        {Name: "string"},
	"citext":      {Name: "string"},
	"timestamp":   {Name: "time.Time", Imports: []string{"time"}},
	"timestamptz": {Name: "time.Time", Imports: []string{"time"}},
	"date":        {Name: "date.Date", Imports: []string{"go.laravel.com/date"}},
	"time":        {Name: "string"},
	"timetz":      {Name: "string"},
	"json":        {Name: "db.JSON[any]", Imports: []string{"go.laravel.com/db"}},
	"jsonb":       {Name: "db.JSON[any]", Imports: []string{"go.laravel.com/db"}},
	"numeric":     {Name: "numeric.Decimal", Imports: []string{"go.laravel.com/numeric"}},
	"uuid":        {Name: "uuid.UUID", Imports: []string{"uuid"}},
	"bytea":       {Name: "[]byte"},
	"float8":      {Name: "float64"},
	"float4":      {Name: "float32"},
	"inet":        {Name: "netip.Addr", Imports: []string{"net/netip"}},
	"cidr":        {Name: "netip.Addr", Imports: []string{"net/netip"}},
}

// columnGoType maps a column to its Go field type. Nullable columns are
// pointers, except slices, which already hold SQL NULL as nil.
func columnGoType(table string, column Column) (goType, error) {
	base, ok := baseGoTypes[column.Type]
	if !ok {
		return goType{}, fmt.Errorf("column %s.%s has type %q, which has no Go type yet", table, column.Name, column.Type)
	}

	if column.Nullable && !strings.HasPrefix(base.Name, "[]") {
		base.Name = "*" + base.Name
	}

	return base, nil
}

func structTag(column Column) string {
	// The ORM assigns integer keys itself, so a default tag on the key says
	// nothing the model can use.
	if column.Default && column.Name != "id" {
		return fmt.Sprintf(`json:"%s" db:"%s,default"`, column.Name, column.Name)
	}

	return fmt.Sprintf(`json:"%s" db:"%s"`, column.Name, column.Name)
}
