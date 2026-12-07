// Command modelgen generates Go model structs for the Coolify Postgres schema.
//
// Run it against the live database:
//
//	go run ./tools/modelgen -dsn "$DATABASE_URL" -out models/schema_gen.go
//
// Or against a pg_dump file, which needs no database:
//
//	go run ./tools/modelgen -sql ../tests/Fixtures/schema/pgsql-schema.sql -out models/schema_gen.go
//
// The generated file holds one struct per table, with a db tag on every
// column, and a TableName method where the table name would not be inferred
// from the struct name.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "modelgen:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("modelgen", flag.ContinueOnError)
	flags.SetOutput(stderr)
	dsn := flags.String("dsn", "", "Postgres connection string; defaults to $DATABASE_URL")
	sqlDump := flags.String("sql", "", "read a pg_dump SQL file instead of a live database")
	schemaName := flags.String("schema", "public", "database schema to read")
	out := flags.String("out", "", "file to write, or - for stdout (required)")
	packageName := flags.String("package", "models", "package name of the generated file")
	if err := flags.Parse(args); err != nil {
		return err
	}

	if *out == "" {
		return errors.New("missing -out")
	}
	if *sqlDump != "" && *dsn != "" {
		return errors.New("pass either -sql or -dsn, not both")
	}

	var (
		tables []Table
		source string
		err    error
	)

	switch {
	case *sqlDump != "":
		tables, err = LoadSQLDump(*sqlDump)
		source = *sqlDump
	default:
		if *dsn == "" {
			*dsn = os.Getenv("DATABASE_URL")
		}
		if *dsn == "" {
			return errors.New("missing -dsn or -sql (or set DATABASE_URL)")
		}

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		tables, err = LoadFromDSN(ctx, *dsn, *schemaName)
		source = "the live " + *schemaName + " schema"
	}
	if err != nil {
		return err
	}

	generated, err := Generate(tables, *packageName, source)
	if err != nil {
		return err
	}

	if *out == "-" {
		_, err = stdout.Write(generated)
		return err
	}

	if err := os.WriteFile(*out, generated, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", *out, err)
	}

	fmt.Fprintf(stderr, "modelgen: wrote %d tables to %s\n", len(tables), *out)

	return nil
}
