package database

import (
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var createTablePattern = regexp.MustCompile(`(?is)^CREATE\s+TABLE(?:\s+IF\s+NOT\s+EXISTS)?\s+` + "`?" + `([A-Za-z0-9_]+)` + "`?" + `\s*\(`)

func TestSchemaSnapshotMatchesMigrations(t *testing.T) {
	snapshot, err := os.ReadFile("../../dbs/schema.sql")
	if err != nil {
		t.Fatalf("read schema snapshot: %v", err)
	}
	migrations, err := loadMigrations()
	if err != nil {
		t.Fatalf("load migrations: %v", err)
	}
	if len(migrations) == 0 {
		t.Fatal("no embedded migrations")
	}
	var migrationSQL strings.Builder
	for _, migration := range migrations {
		migrationSQL.WriteString(migration.SQL)
		migrationSQL.WriteByte('\n')
	}

	snapshotTables := createTables(t, string(snapshot))
	migrationTables := createTables(t, migrationSQL.String())
	snapshotNames := keys(snapshotTables)
	migrationNames := keys(migrationTables)
	if strings.Join(snapshotNames, ",") != strings.Join(migrationNames, ",") {
		t.Fatalf("dbs/schema.sql and embedded migrations create different tables:\nsnapshot=%v\nmigrations=%v", snapshotNames, migrationNames)
	}
	required, err := RequiredVersion()
	if err != nil {
		t.Fatal(err)
	}
	if migrations[len(migrations)-1].Version != required {
		t.Fatalf("required version = %d, latest migration = %d", required, migrations[len(migrations)-1].Version)
	}
	if !strings.Contains(string(snapshot), "VALUES ("+strconv.FormatUint(required, 10)+", '") {
		t.Fatalf("dbs/schema.sql does not record schema version %d", required)
	}
}

func TestValidateMigrationNames(t *testing.T) {
	migrations := []Migration{{Version: 1, Name: "001_init"}, {Version: 2, Name: "002_project_managed_files"}}
	if err := validateMigrationNames(map[uint64]string{1: "001_init", 2: "002_project_managed_files"}, migrations); err != nil {
		t.Fatalf("matching names rejected: %v", err)
	}
	if err := validateMigrationNames(map[uint64]string{1: "001_init_old"}, migrations); err == nil || !strings.Contains(err.Error(), "named") {
		t.Fatalf("renamed migration error = %v", err)
	}
	if err := validateMigrationNames(map[uint64]string{3: "003_unknown"}, migrations); err == nil || !strings.Contains(err.Error(), "unknown migration") {
		t.Fatalf("unknown migration error = %v", err)
	}
}

func createTables(t *testing.T, input string) map[string]string {
	t.Helper()
	statements, err := splitSQL(input)
	if err != nil {
		t.Fatalf("split SQL: %v", err)
	}
	tables := map[string]string{}
	for _, statement := range statements {
		normalized := strings.Join(strings.Fields(statement), " ")
		match := createTablePattern.FindStringSubmatch(normalized)
		if len(match) != 2 {
			continue
		}
		tables[match[1]] = normalized
	}
	if len(tables) == 0 {
		t.Fatal("no CREATE TABLE statements found")
	}
	return tables
}

func keys(values map[string]string) []string {
	result := make([]string, 0, len(values))
	for key := range values {
		result = append(result, key)
	}
	sort.Strings(result)
	return result
}
