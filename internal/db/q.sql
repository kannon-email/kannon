-- name: GetDomains :many
SELECT
    d.id, d.domain, d.created_at, d.tracking,
    k.selector AS dkim_selector, k.private_key AS dkim_private_key, k.public_key AS dkim_public_key
FROM domains d
    JOIN dkim_keys k ON k.domain = d.domain AND k.signing
ORDER BY d.id
;

-- name: FindDomain :one
SELECT
    d.id, d.domain, d.created_at, d.tracking,
    k.selector AS dkim_selector, k.private_key AS dkim_private_key, k.public_key AS dkim_public_key
FROM domains d
    JOIN dkim_keys k ON k.domain = d.domain AND k.signing
    WHERE d.domain = $1
;

-- name: ListDomainsPage :many
SELECT
    d.id, d.domain, d.created_at, d.tracking,
    k.selector AS dkim_selector, k.private_key AS dkim_private_key, k.public_key AS dkim_public_key
FROM domains d
    JOIN dkim_keys k ON k.domain = d.domain AND k.signing
    WHERE d.domain > @after
    ORDER BY d.domain
    LIMIT @page_size
;

-- name: CreateDomain :one
WITH d AS (
    INSERT INTO domains (domain) VALUES (@domain)
    RETURNING id, domain, created_at, tracking
), k AS (
    INSERT INTO dkim_keys (domain, selector, private_key, public_key, signing)
    SELECT d.domain, @dkim_selector, @dkim_private_key, @dkim_public_key, TRUE FROM d
    RETURNING selector, private_key, public_key
)
SELECT
    d.id, d.domain, d.created_at, d.tracking,
    k.selector AS dkim_selector, k.private_key AS dkim_private_key, k.public_key AS dkim_public_key
FROM d, k
;

-- name: SetDomainTracking :one
UPDATE domains d
    SET tracking = $2
    FROM dkim_keys k
    WHERE d.domain = $1 AND k.domain = d.domain AND k.signing
    RETURNING
    d.id, d.domain, d.created_at, d.tracking,
    k.selector AS dkim_selector, k.private_key AS dkim_private_key, k.public_key AS dkim_public_key
;

-- name: FindTemplate :one
SELECT * FROM templates
WHERE template_id = $1
AND domain = $2;