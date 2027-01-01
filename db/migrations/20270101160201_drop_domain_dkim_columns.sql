-- migrate:up
-- The contract half of the move to dkim_keys (ADR 0020). Processes of the release that created
-- dkim_keys never name these columns, so they keep working; those of an earlier one stop signing.
DROP TRIGGER copy_domain_keypair_to_dkim_keys ON domains;
DROP FUNCTION copy_domain_keypair_to_dkim_keys();
DROP TRIGGER copy_dkim_key_to_domain_keypair ON dkim_keys;
DROP FUNCTION copy_dkim_key_to_domain_keypair();

-- A Domain with no signing key would vanish from every read, and its keypair would go with the columns.
DO $$
DECLARE
    unsigned TEXT;
BEGIN
    SELECT string_agg(d.domain, ', ' ORDER BY d.domain) INTO unsigned
    FROM domains d
    WHERE NOT EXISTS (SELECT 1 FROM dkim_keys k WHERE k.domain = d.domain AND k.signing);
    IF unsigned IS NOT NULL THEN
        RAISE EXCEPTION 'no signing row in dkim_keys for: %', unsigned;
    END IF;
END $$;

ALTER TABLE domains
    DROP COLUMN dkim_private_key,
    DROP COLUMN dkim_public_key;

-- migrate:down
ALTER TABLE domains
    ADD COLUMN dkim_private_key VARCHAR NOT NULL DEFAULT '',
    ADD COLUMN dkim_public_key VARCHAR NOT NULL DEFAULT '';

UPDATE domains d SET dkim_private_key = k.private_key, dkim_public_key = k.public_key
FROM dkim_keys k WHERE k.domain = d.domain AND k.signing;

CREATE FUNCTION copy_domain_keypair_to_dkim_keys() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO dkim_keys (domain, selector, private_key, public_key, signing)
    VALUES (NEW.domain, 'kannon', NEW.dkim_private_key, NEW.dkim_public_key, TRUE);
    RETURN NULL;
END $$;
CREATE TRIGGER copy_domain_keypair_to_dkim_keys AFTER INSERT ON domains
    FOR EACH ROW WHEN (NEW.dkim_private_key <> '') EXECUTE FUNCTION copy_domain_keypair_to_dkim_keys();

CREATE FUNCTION copy_dkim_key_to_domain_keypair() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE domains SET dkim_private_key = NEW.private_key, dkim_public_key = NEW.public_key
    WHERE domain = NEW.domain AND dkim_private_key = '';
    RETURN NULL;
END $$;
CREATE TRIGGER copy_dkim_key_to_domain_keypair AFTER INSERT ON dkim_keys
    FOR EACH ROW WHEN (NEW.signing) EXECUTE FUNCTION copy_dkim_key_to_domain_keypair();
