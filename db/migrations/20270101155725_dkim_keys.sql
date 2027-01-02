-- migrate:up
-- The DKIM keypair leaves the domains row for a table of its own (ADR 0020). This is the expand half:
-- the old columns stay for processes of the previous release, and a later release drops them.
--
-- This ALTER comes first because it locks domains until commit: no Domain can be created between
-- the copy below and the triggers.
ALTER TABLE domains
    ALTER COLUMN dkim_private_key SET DEFAULT '',
    ALTER COLUMN dkim_public_key SET DEFAULT '';

CREATE TABLE dkim_keys (
    domain VARCHAR(254) NOT NULL REFERENCES domains (domain) ON DELETE CASCADE,
    selector VARCHAR NOT NULL CHECK (selector <> ''),
    private_key VARCHAR NOT NULL,
    public_key VARCHAR NOT NULL,
    signing BOOLEAN NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (domain, selector)
);

CREATE UNIQUE INDEX dkim_keys_one_signing_per_domain ON dkim_keys (domain) WHERE signing;

INSERT INTO dkim_keys (domain, selector, private_key, public_key, signing, created_at)
SELECT domain, 'kannon', dkim_private_key, dkim_public_key, TRUE, created_at AT TIME ZONE 'UTC'
FROM domains;

-- A Domain created by a process of the previous release.
CREATE FUNCTION copy_domain_keypair_to_dkim_keys() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO dkim_keys (domain, selector, private_key, public_key, signing)
    VALUES (NEW.domain, 'kannon', NEW.dkim_private_key, NEW.dkim_public_key, TRUE);
    RETURN NULL;
END $$;
CREATE TRIGGER copy_domain_keypair_to_dkim_keys AFTER INSERT ON domains
    FOR EACH ROW WHEN (NEW.dkim_private_key <> '') EXECUTE FUNCTION copy_domain_keypair_to_dkim_keys();

-- A Domain created by this release, which a process of the previous one may have to sign for.
CREATE FUNCTION copy_dkim_key_to_domain_keypair() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE domains SET dkim_private_key = NEW.private_key, dkim_public_key = NEW.public_key
    WHERE domain = NEW.domain AND dkim_private_key = '';
    RETURN NULL;
END $$;
CREATE TRIGGER copy_dkim_key_to_domain_keypair AFTER INSERT ON dkim_keys
    FOR EACH ROW WHEN (NEW.signing) EXECUTE FUNCTION copy_dkim_key_to_domain_keypair();

-- migrate:down
DROP TRIGGER copy_domain_keypair_to_dkim_keys ON domains;
DROP FUNCTION copy_domain_keypair_to_dkim_keys();
DROP TABLE dkim_keys;
DROP FUNCTION copy_dkim_key_to_domain_keypair();
ALTER TABLE domains
    ALTER COLUMN dkim_private_key DROP DEFAULT,
    ALTER COLUMN dkim_public_key DROP DEFAULT;
