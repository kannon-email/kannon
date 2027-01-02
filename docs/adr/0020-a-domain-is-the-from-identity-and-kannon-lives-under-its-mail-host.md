# A Domain is the From identity, and Kannon lives under its Mail Host

Kannon told customers to register a sending subdomain (`k.acme.com`) in order to send
From `acme.com`. The belief behind it was that the root could not be shared with the
company's mail provider. Only one thing actually conflicts: the return path. Bounces come
back to `bump_…@<Domain>`, so a Domain on the root needs the root's MX, which belongs to
the mail provider, and a place in the root's only SPF record. DKIM never conflicted, as
every selector is a name of its own.

A Domain is therefore the host its mail is From, root included, and everything Kannon
needs to receive moves to its **Mail Host**, a subdomain that is `kmail.<Domain>` unless
the customer picks another. The Mail Host is one CNAME to the installation's mail target.
A CNAME carries the target's MX, SPF and address, so this single record serves bounces,
SPF and tracking. The customer publishes two records, DKIM and the CNAME, and touches
neither the MX nor the SPF of the root.

## Considered Options

- **Keep registering a subdomain** (what we did). It needs four records, signs
  `d=k.acme.com`, which fails DMARC under strict DKIM alignment, and depends on letting a
  Domain send From any parent host.
- **Return path on a host of the installation.** No CNAME to publish, but SPF is then
  never aligned, so DMARC rests on DKIM alone, and every Domain shares the reputation of
  one bounce host.
- **Keep the subdomain as the tenant and let it sign for several names**, a many-to-many
  between Domains and signing names. Existing Domains would have improved without a
  migration, at the price of a tenant whose name is not the one it sends as. We chose the
  simpler model and ask Domains to migrate.
- **DKIM through CNAMEs to keys Kannon publishes.** Rotation would need no work from the
  customer, but every installation would have to publish keys in a DNS zone of its own.
  Left open until rotation is designed.

## Consequences

- A Domain without a Mail Host is a legacy Domain and behaves exactly as before. There is
  no flag and no deadline, and setting a Mail Host is what ends the legacy state.
- A Mail Host is a subdomain of its own Domain and is never shared. Without that rule a
  Domain could claim another tenant's Mail Host, which already points at Kannon, and
  serve its own links from it.
- The host no longer says which Domain it belongs to. Tracking tokens carry their host and
  return paths name their Domain, so mail already sent survives a change of Mail Host for
  as long as the old CNAME is kept.
- A Domain with a Mail Host sends only after Domain Verification. An installation with no
  public DNS, such as a development one, turns the requirement off.
- DKIM Keys live in a table of their own, with their selector, so that a Domain can hold
  several. Until rotation exists each Domain has one, under the selector `kannon`.
- A Domain may still send From a parent host. That rule goes once the legacy Domains that
  rely on it have migrated.
