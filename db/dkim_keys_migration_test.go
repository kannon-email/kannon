package dbschema

import (
	iofs "io/fs"
	"net/url"
	"path"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/amacneil/dbmate/v2/pkg/dbmate"
	"github.com/jackc/pgx/v5"
	"github.com/kannon-email/kannon/internal/tests"
	"github.com/stretchr/testify/require"
)

const (
	beforeDKIMKeys   = "20261101173452"
	expandDKIMKeys   = "20270101155725"
	contractDKIMKeys = "20270101160201"
)

func TestMain(m *testing.M) { tests.Main(m.Run) }

// The statements the release before the DKIM Key table runs, which must work on the new schema: the
// migration is applied while its processes are still running.
const (
	previousCreateDomain = `INSERT INTO domains (domain, dkim_private_key, dkim_public_key) VALUES ($1, $2, $3)
		RETURNING id, domain, created_at, dkim_private_key, dkim_public_key, tracking`
	previousSigningKey = `SELECT dkim_private_key, dkim_public_key FROM domains WHERE domain = $1`
)

type dkimKey struct {
	Selector, PrivateKey, PublicKey string
	Signing                         bool
}

func TestExpandDKIMKeys(t *testing.T) {
	dbURL := emptyDatabase(t)
	migrateTo(t, dbURL, beforeDKIMKeys)
	conn := connect(t, dbURL)
	exec(t, conn, previousCreateDomain, "existing.test", "existing-private", "existing-public")
	var createdAt string
	require.NoError(t, conn.QueryRow(t.Context(), `SELECT created_at::text FROM domains`).Scan(&createdAt))

	migrateTo(t, dbURL, expandDKIMKeys)

	t.Run("an existing Domain keeps its key under the published selector", func(t *testing.T) {
		require.Equal(t, []dkimKey{{"kannon", "existing-private", "existing-public", true}}, dkimKeys(t, conn, "existing.test"))
		requirePreviousReleaseSignsWith(t, conn, "existing.test", "existing-private", "existing-public")
		var copied string
		require.NoError(t, conn.QueryRow(t.Context(),
			`SELECT (created_at AT TIME ZONE 'UTC')::text FROM dkim_keys WHERE domain = 'existing.test'`).Scan(&copied))
		require.Equal(t, createdAt, copied)
	})

	t.Run("a Domain created by the previous release gets its DKIM Key", func(t *testing.T) {
		exec(t, conn, previousCreateDomain, "old-process.test", "old-private", "old-public")
		require.Equal(t, []dkimKey{{"kannon", "old-private", "old-public", true}}, dkimKeys(t, conn, "old-process.test"))
	})

	t.Run("the previous release signs for a Domain created by this one", func(t *testing.T) {
		exec(t, conn, `INSERT INTO domains (domain) VALUES ($1)`, "new-process.test")
		exec(t, conn, `INSERT INTO dkim_keys (domain, selector, private_key, public_key, signing) VALUES ($1, 'kannon', $2, $3, TRUE)`,
			"new-process.test", "new-private", "new-public")
		requirePreviousReleaseSignsWith(t, conn, "new-process.test", "new-private", "new-public")
	})
}

// That the release which created dkim_keys runs on the contracted schema needs no test here: no query
// changed since, and every repository test runs on that schema.
func TestContractDKIMKeys(t *testing.T) {
	dbURL := emptyDatabase(t)
	migrateTo(t, dbURL, beforeDKIMKeys)
	conn := connect(t, dbURL)
	exec(t, conn, previousCreateDomain, "existing.test", "existing-private", "existing-public")
	migrateTo(t, dbURL, expandDKIMKeys)
	want := dkimKeys(t, conn, "existing.test")

	exec(t, conn, `UPDATE dkim_keys SET signing = FALSE`)
	err := tryMigrateTo(t, dbURL, contractDKIMKeys)
	require.ErrorContains(t, err, "no signing row in dkim_keys for: existing.test")
	requirePreviousReleaseSignsWith(t, conn, "existing.test", "existing-private", "existing-public")

	exec(t, conn, `UPDATE dkim_keys SET signing = TRUE`)
	migrateTo(t, dbURL, contractDKIMKeys)
	require.Equal(t, want, dkimKeys(t, conn, "existing.test"))
	_, err = conn.Exec(t.Context(), `SELECT dkim_private_key FROM domains`)
	require.ErrorContains(t, err, "does not exist")
}

func emptyDatabase(t *testing.T) string {
	t.Helper()
	dbURL, purge, err := tests.TestPostgresURL()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, purge()) })
	return dbURL
}

func connect(t *testing.T, dbURL string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), dbURL)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close(t.Context()) })
	return conn
}

// migrateTo applies the embedded migrations up to and including version, as an installation that
// stopped at that release would have.
func migrateTo(t *testing.T, dbURL, version string) {
	t.Helper()
	require.NoError(t, tryMigrateTo(t, dbURL, version))
}

func tryMigrateTo(t *testing.T, dbURL, version string) error {
	t.Helper()
	files, err := iofs.Glob(fs, "migrations/*.sql")
	require.NoError(t, err)
	upTo := fstest.MapFS{}
	for _, file := range files {
		if applied, _, _ := strings.Cut(path.Base(file), "_"); applied > version {
			continue
		}
		data, err := iofs.ReadFile(fs, file)
		require.NoError(t, err)
		upTo[file] = &fstest.MapFile{Data: data}
	}
	u, err := url.Parse(dbURL)
	require.NoError(t, err)
	migrator := dbmate.New(u)
	migrator.FS = upTo
	migrator.MigrationsDir = []string{"migrations"}
	migrator.AutoDumpSchema = false
	return migrator.Migrate()
}

func exec(t *testing.T, conn *pgx.Conn, sql string, args ...any) {
	t.Helper()
	_, err := conn.Exec(t.Context(), sql, args...)
	require.NoError(t, err)
}

func dkimKeys(t *testing.T, conn *pgx.Conn, domain string) []dkimKey {
	t.Helper()
	rows, err := conn.Query(t.Context(), `SELECT selector, private_key, public_key, signing FROM dkim_keys WHERE domain = $1`, domain)
	require.NoError(t, err)
	keys, err := pgx.CollectRows(rows, pgx.RowToStructByPos[dkimKey])
	require.NoError(t, err)
	return keys
}

func requirePreviousReleaseSignsWith(t *testing.T, conn *pgx.Conn, domain, private, public string) {
	t.Helper()
	var gotPrivate, gotPublic string
	require.NoError(t, conn.QueryRow(t.Context(), previousSigningKey, domain).Scan(&gotPrivate, &gotPublic))
	require.Equal(t, private, gotPrivate)
	require.Equal(t, public, gotPublic)
}
