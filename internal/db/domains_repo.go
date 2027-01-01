package sqlc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kannon-email/kannon/internal/domains"
	"github.com/kannon-email/kannon/internal/keyset"
	"github.com/kannon-email/kannon/internal/tracking"
	"github.com/kannon-email/kannon/internal/values"
)

type domainsRepository struct {
	db *pgxpool.Pool
}

// NewDomainsRepository creates a new PostgreSQL-backed SenderDomain repository.
func NewDomainsRepository(db *pgxpool.Pool) domains.Repository {
	return &domainsRepository{db: db}
}

func (r *domainsRepository) Create(ctx context.Context, d *domains.Domain) error {
	q := New(r.db)
	key := d.SigningKey()
	row, err := q.CreateDomain(ctx, CreateDomainParams{
		Domain:         d.Name().String(),
		DkimSelector:   key.Selector,
		DkimPrivateKey: key.PrivateKey,
		DkimPublicKey:  key.PublicKey,
	})
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "domains_domain_key" {
			return domains.ErrDomainAlreadyExists
		}
		return err
	}
	var policy tracking.Policy
	if err := json.Unmarshal(row.Tracking, &policy); err != nil {
		return fmt.Errorf("domain row %q holds a malformed tracking policy: %w", row.Domain, err)
	}
	loaded, err := rowToDomain(domainRow{
		ID:             row.ID,
		Domain:         row.Domain,
		CreatedAt:      row.CreatedAt,
		Tracking:       policy,
		DkimSelector:   row.DkimSelector,
		DkimPrivateKey: row.DkimPrivateKey,
		DkimPublicKey:  row.DkimPublicKey,
	})
	if err != nil {
		return err
	}
	*d = *loaded
	return nil
}

func (r *domainsRepository) SetTrackingPolicy(ctx context.Context, domain values.DomainName, p tracking.Policy) (*domains.Domain, error) {
	q := New(r.db)
	row, err := q.SetDomainTracking(ctx, SetDomainTrackingParams{
		Domain:   domain.String(),
		Tracking: p.Normalized(),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domains.ErrDomainNotFound
		}
		return nil, err
	}
	return rowToDomain(domainRow(row))
}

func (r *domainsRepository) FindByName(ctx context.Context, domain values.DomainName) (*domains.Domain, error) {
	q := New(r.db)
	row, err := q.FindDomain(ctx, domain.String())
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domains.ErrDomainNotFound
		}
		return nil, err
	}
	return rowToDomain(domainRow(row))
}

func (r *domainsRepository) List(ctx context.Context) ([]*domains.Domain, error) {
	q := New(r.db)
	rows, err := q.GetDomains(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*domains.Domain, 0, len(rows))
	for _, row := range rows {
		d, err := rowToDomain(domainRow(row))
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

// domainRow is the shape every query that reads a Domain returns: the Domain and its signing DKIM Key.
type domainRow FindDomainRow

// rowToDomain rebuilds the entity from its row. The stored name goes back through
// values.Parse rather than being trusted: a row predating the canonical form must not become
// a Domain whose name no Grant and no query can match, so the data fault is named instead.
func rowToDomain(row domainRow) (*domains.Domain, error) {
	name, err := values.Parse(row.Domain)
	if err != nil {
		return nil, fmt.Errorf("domain row %q holds a non-canonical name: %w", row.Domain, err)
	}
	return domains.Load(domains.LoadParams{
		ID:     row.ID,
		Domain: name,
		SigningKey: domains.DKIMKey{
			Selector:   row.DkimSelector,
			PrivateKey: row.DkimPrivateKey,
			PublicKey:  row.DkimPublicKey,
		},
		CreatedAt: row.CreatedAt.Time,
		// Normalised on the way out, so a Domain always states a ceiling on both axes. A ceiling
		// that states nothing enforces nothing (ADR 0003), and that invariant should rest on one
		// enforcement point rather than on the column default and the write path both holding.
		Tracking: row.Tracking.Normalized(),
	}), nil
}

// ListPage uses the unique Domain name as an exclusive keyset boundary.
func (r *domainsRepository) ListPage(ctx context.Context, page keyset.Page[values.DomainName]) ([]*domains.Domain, error) {
	after := ""
	if page.After != nil {
		after = page.After.String()
	}
	rows, err := New(r.db).ListDomainsPage(ctx, ListDomainsPageParams{After: after, PageSize: int32(page.Limit)})
	if err != nil {
		return nil, err
	}
	out := make([]*domains.Domain, 0, len(rows))
	for _, row := range rows {
		d, err := rowToDomain(domainRow(row))
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}
