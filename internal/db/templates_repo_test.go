package sqlc

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/kannon-email/kannon/internal/templates"
	"github.com/kannon-email/kannon/internal/values"
	"github.com/stretchr/testify/require"
)

type templatesTestHelper struct{}

func (h templatesTestHelper) CreateDomain(t *testing.T) values.DomainName {
	ctx := t.Context()
	domainName := fmt.Sprintf("test-tpl-%d.com", time.Now().UnixNano())
	_, err := q.CreateDomain(ctx, CreateDomainParams{
		Domain:         domainName,
		DkimSelector:   "kannon",
		DkimPrivateKey: "test-private",
		DkimPublicKey:  "test-public",
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		//nolint:errcheck // best-effort test cleanup
		db.Exec(cleanupCtx, "DELETE FROM templates WHERE domain = $1", domainName)
		//nolint:errcheck // best-effort test cleanup
		db.Exec(cleanupCtx, "DELETE FROM domains WHERE domain = $1", domainName)
	})
	return values.MustParse(domainName)
}

func TestTemplatesRepository(t *testing.T) {
	repo := NewTemplatesRepository(db)
	templates.RunRepoSpec(t, repo, templatesTestHelper{})
}
