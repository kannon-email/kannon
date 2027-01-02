// Package domains defines the SenderDomain domain entity per CONTEXT.md: the sender-tenant
// identity (domain name + DKIM Keys) under which Batches are authored and mail is signed. The
// Go type is Domain for historical reasons; wire payload proto Domain.
package domains

import (
	"github.com/kannon-email/kannon/internal/apperr"
	"time"

	"github.com/kannon-email/kannon/internal/dkim"
	"github.com/kannon-email/kannon/internal/tracking"
	"github.com/kannon-email/kannon/internal/values"
)

// Domain errors.
var (
	ErrDomainAlreadyExists = apperr.New(apperr.Conflict, "domain_already_exists", "domain already exists")
	ErrDomainNotFound      = apperr.New(apperr.NotFound, "not_found", "domain not found")
)

// defaultSelector is the selector of every Domain's first DKIM Key. Customers have published their
// key under it, so it cannot change for a key that already exists.
const defaultSelector = "kannon"

// DKIMKey is a keypair that signs a Domain's mail, published under its selector.
type DKIMKey struct {
	Selector   string
	PrivateKey string
	PublicKey  string
}

// Domain is the SenderDomain entity: a sender-tenant identified by its domain
// name. Storage may hold several DKIM Keys for it; the entity carries the one that signs.
type Domain struct {
	id         int32
	domain     values.DomainName
	signingKey DKIMKey
	createdAt  time.Time
	tracking   tracking.Policy
}

// New creates a new SenderDomain with a freshly generated DKIM Key. The numeric id, createdAt
// and Tracking Policy are populated by the repository on Create, so the starting Policy is stated
// only by the column default. The name needs no check: only Parse can have produced it.
func New(domain values.DomainName) (*Domain, error) {
	keys, err := dkim.GenerateDKIMKeysPair()
	if err != nil {
		return nil, err
	}
	return &Domain{
		domain:     domain,
		signingKey: DKIMKey{Selector: defaultSelector, PrivateKey: keys.PrivateKey, PublicKey: keys.PublicKey},
	}, nil
}

// LoadParams contains all fields needed to rehydrate a Domain from storage.
type LoadParams struct {
	ID         int32
	Domain     values.DomainName
	SigningKey DKIMKey
	CreatedAt  time.Time
	Tracking   tracking.Policy
}

// Load rehydrates a Domain from stored data (used by repository implementations).
func Load(p LoadParams) *Domain {
	return &Domain{
		id:         p.ID,
		domain:     p.Domain,
		signingKey: p.SigningKey,
		createdAt:  p.CreatedAt,
		tracking:   p.Tracking,
	}
}

func (d *Domain) ID() int32            { return d.id }
func (d *Domain) CreatedAt() time.Time { return d.createdAt }

// SigningKey is the DKIM Key the Domain's mail is signed with.
func (d *Domain) SigningKey() DKIMKey { return d.signingKey }

// Name is the Domain's canonical domain name. It is what a Repository, and
// later an authorization Anchor, is addressed with: both must be unable to
// receive anything but a canonical name.
func (d *Domain) Name() values.DomainName { return d.domain }

// Domain renders the domain name for the wire, for logs and for the string-shaped places it is
// interpolated (a Batch id, an email address, a DKIM selector). It exists beside Name so that
// rendering is never a reason to hand a bare string to something that should demand the type.
func (d *Domain) Domain() string { return d.domain.String() }

// TrackingPolicy is the Domain's Tracking Policy: the ceiling every Batch and
// Recipient of this Domain is resolved against.
func (d *Domain) TrackingPolicy() tracking.Policy { return d.tracking }
