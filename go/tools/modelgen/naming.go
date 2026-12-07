package main

import (
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/str"
)

// singularOverrides are table names the inflector cannot singularize.
var singularOverrides = map[string]string{
	"standalone_redis": "standalone_redis",
}

// tableBase is the singular form of a table name. A name whose singular
// pluralizes back to a different word is used as it is, such as team_user.
func tableBase(table string) string {
	if base, ok := singularOverrides[table]; ok {
		return base
	}

	base := str.Singular(table)
	if str.Plural(base) != table {
		return table
	}

	return base
}

// typeName derives the Go struct name from a table name.
func typeName(table string) string {
	var name strings.Builder

	for _, word := range strings.Split(tableBase(table), "_") {
		if word != "" {
			name.WriteString(upperFirst(word))
		}
	}

	return name.String()
}

// needsTableName reports whether the ORM would infer a table name other than
// this one from the struct name.
func needsTableName(table string) bool {
	return db.TableName(typeName(table)) != table
}

// initialisms are written in capitals in Go field names: ID, not Id.
var initialisms = map[string]bool{
	"acme":  true,
	"api":   true,
	"cpu":   true,
	"dns":   true,
	"fqdn":  true,
	"http":  true,
	"https": true,
	"id":    true,
	"ip":    true,
	"json":  true,
	"os":    true,
	"ram":   true,
	"s3":    true,
	"sql":   true,
	"ssh":   true,
	"ssl":   true,
	"tcp":   true,
	"tls":   true,
	"ttl":   true,
	"udp":   true,
	"ui":    true,
	"url":   true,
	"uri":   true,
	"uuid":  true,
}

// fieldName derives the Go field name from a column name.
func fieldName(column string) string {
	var name strings.Builder

	for _, word := range strings.Split(column, "_") {
		if word == "" {
			continue
		}
		if initialisms[word] {
			name.WriteString(strings.ToUpper(word))
			continue
		}
		name.WriteString(upperFirst(word))
	}

	return name.String()
}

func upperFirst(word string) string {
	return strings.ToUpper(word[:1]) + word[1:]
}
