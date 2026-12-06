package database

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migration is one immutable schema version.
type Migration struct {
	Version uint64
	Name    string
	SQL     string
}

// RequiredVersion returns the highest embedded migration version.
func RequiredVersion() (uint64, error) {
	migrations, err := loadMigrations()
	if err != nil {
		return 0, err
	}
	if len(migrations) == 0 {
		return 0, nil
	}
	return migrations[len(migrations)-1].Version, nil
}

func loadMigrations() ([]Migration, error) {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return nil, err
	}
	var migrations []Migration
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		versionText, _, ok := strings.Cut(entry.Name(), "_")
		if !ok {
			return nil, fmt.Errorf("migration %s must start with a numeric version", entry.Name())
		}
		version, err := strconv.ParseUint(versionText, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("migration %s has invalid version: %w", entry.Name(), err)
		}
		content, err := migrationFiles.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return nil, err
		}
		migrations = append(migrations, Migration{Version: version, Name: strings.TrimSuffix(entry.Name(), ".sql"), SQL: string(content)})
	}
	sort.Slice(migrations, func(i, j int) bool { return migrations[i].Version < migrations[j].Version })
	for i := 1; i < len(migrations); i++ {
		if migrations[i].Version == migrations[i-1].Version {
			return nil, fmt.Errorf("duplicate migration version %d", migrations[i].Version)
		}
	}
	return migrations, nil
}

// CurrentVersion returns the highest applied migration version.
func CurrentVersion(ctx context.Context, db *sql.DB) (uint64, error) {
	if _, err := db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS `schema_migrations` (`version` BIGINT UNSIGNED NOT NULL, `name` VARCHAR(255) NOT NULL, `applied_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3), PRIMARY KEY (`version`)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4"); err != nil {
		return 0, fmt.Errorf("ensure schema_migrations: %w", err)
	}
	var version sql.NullInt64
	if err := db.QueryRowContext(ctx, "SELECT MAX(version) FROM schema_migrations").Scan(&version); err != nil {
		return 0, err
	}
	if !version.Valid {
		return 0, nil
	}
	return uint64(version.Int64), nil
}

// CheckVersion verifies that the schema matches the embedded binary.
func CheckVersion(ctx context.Context, db *sql.DB) (uint64, error) {
	current, err := CurrentVersion(ctx, db)
	if err != nil {
		return 0, err
	}
	migrations, err := loadMigrations()
	if err != nil {
		return 0, err
	}
	if len(migrations) == 0 {
		return current, nil
	}
	required := migrations[len(migrations)-1].Version
	if current < required {
		return current, fmt.Errorf("database schema version %d is older than required %d; run `docker-ops migrate`", current, required)
	}
	if current > required {
		return current, fmt.Errorf("database schema version %d is newer than this binary supports (%d)", current, required)
	}
	if err := validateAppliedMigrationNames(ctx, db, migrations); err != nil {
		return current, err
	}
	return current, nil
}

func validateAppliedMigrationNames(ctx context.Context, db *sql.DB, migrations []Migration) error {
	rows, err := db.QueryContext(ctx, "SELECT version, name FROM schema_migrations ORDER BY version")
	if err != nil {
		return fmt.Errorf("read schema migration names: %w", err)
	}
	defer rows.Close()

	applied := make(map[uint64]string, len(migrations))
	for rows.Next() {
		var version uint64
		var name string
		if err := rows.Scan(&version, &name); err != nil {
			return err
		}
		applied[version] = name
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return validateMigrationNames(applied, migrations)
}

func validateMigrationNames(applied map[uint64]string, migrations []Migration) error {
	expected := make(map[uint64]string, len(migrations))
	for _, migration := range migrations {
		expected[migration.Version] = migration.Name
	}
	for version, name := range applied {
		expectedName, ok := expected[version]
		if !ok {
			return fmt.Errorf("database schema contains unknown migration %d (%s); recreate the database from a clean schema", version, name)
		}
		if name != expectedName {
			return fmt.Errorf("database schema migration %d is named %q, this binary requires %q; recreate or repair schema_migrations", version, name, expectedName)
		}
	}
	return nil
}

// Migrate applies all pending migrations. A MySQL advisory lock prevents two
// migration processes from racing even if the instance lock is misconfigured.
func Migrate(ctx context.Context, db *sql.DB) (applied []uint64, err error) {
	var gotLock sql.NullInt64
	if err := db.QueryRowContext(ctx, "SELECT GET_LOCK('docker_ops:migrate', 30)").Scan(&gotLock); err != nil {
		return nil, fmt.Errorf("acquire migration lock: %w", err)
	}
	if !gotLock.Valid || gotLock.Int64 != 1 {
		return nil, errors.New("could not acquire migration lock")
	}
	defer func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var released sql.NullInt64
		releaseErr := db.QueryRowContext(releaseCtx, "SELECT RELEASE_LOCK('docker_ops:migrate')").Scan(&released)
		if releaseErr == nil && (!released.Valid || released.Int64 != 1) {
			releaseErr = errors.New("migration lock was not held")
		}
		if releaseErr != nil && err == nil {
			err = fmt.Errorf("release migration lock: %w", releaseErr)
		}
	}()

	current, err := CurrentVersion(ctx, db)
	if err != nil {
		return nil, err
	}
	migrations, err := loadMigrations()
	if err != nil {
		return nil, err
	}
	for _, migration := range migrations {
		if migration.Version <= current {
			continue
		}
		statements, err := splitSQL(migration.SQL)
		if err != nil {
			return applied, fmt.Errorf("%s: %w", migration.Name, err)
		}
		for index, statement := range statements {
			if _, err := db.ExecContext(ctx, statement); err != nil {
				return applied, fmt.Errorf("%s statement %d: %w", migration.Name, index+1, err)
			}
		}
		if _, err := db.ExecContext(ctx, "INSERT INTO schema_migrations (version, name) VALUES (?, ?)", migration.Version, migration.Name); err != nil {
			return applied, fmt.Errorf("record %s: %w", migration.Name, err)
		}
		applied = append(applied, migration.Version)
	}
	if err := validateAppliedMigrationNames(ctx, db, migrations); err != nil {
		return applied, err
	}
	return applied, nil
}

func splitSQL(input string) ([]string, error) {
	var statements []string
	var b strings.Builder
	var quote byte
	lineComment := false
	blockComment := false
	for i := 0; i < len(input); i++ {
		ch := input[i]
		if lineComment {
			if ch == '\n' {
				lineComment = false
				b.WriteByte(ch)
			}
			continue
		}
		if blockComment {
			if ch == '*' && i+1 < len(input) && input[i+1] == '/' {
				blockComment = false
				i++
			}
			continue
		}
		if quote != 0 {
			b.WriteByte(ch)
			if ch == '\\' && i+1 < len(input) {
				b.WriteByte(input[i+1])
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '\'' || ch == '"' || ch == '`' {
			quote = ch
			b.WriteByte(ch)
			continue
		}
		if ch == '-' && i+1 < len(input) && input[i+1] == '-' {
			lineComment = true
			i++
			continue
		}
		if ch == '#' {
			lineComment = true
			continue
		}
		if ch == '/' && i+1 < len(input) && input[i+1] == '*' {
			blockComment = true
			i++
			continue
		}
		if ch == ';' {
			statement := strings.TrimSpace(b.String())
			if statement != "" {
				statements = append(statements, statement)
			}
			b.Reset()
			continue
		}
		b.WriteByte(ch)
	}
	if quote != 0 {
		return nil, errors.New("unterminated quoted string")
	}
	if statement := strings.TrimSpace(b.String()); statement != "" {
		statements = append(statements, statement)
	}
	return statements, nil
}

// Cleanup removes expired sessions and old terminal audit rows as part of the
// periodic retention job.
func Cleanup(ctx context.Context, db *sql.DB, jobDays, auditDays int) error {
	cutoffJobs := time.Now().Add(-time.Duration(jobDays) * 24 * time.Hour)
	cutoffAudit := time.Now().Add(-time.Duration(auditDays) * 24 * time.Hour)
	if _, err := db.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at < NOW(3)"); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM jobs WHERE status IN (?,?,?) AND finished_at IS NOT NULL AND finished_at < ?", JobSuccess, JobFailed, JobInterrupted, cutoffJobs); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM audit_logs WHERE created_at < ?", cutoffAudit); err != nil {
		return err
	}
	return nil
}
