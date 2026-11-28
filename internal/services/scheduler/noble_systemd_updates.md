# Noble systemd maintenance profiles

The Noble cron and Cronie loader profiles accept the reviewed, coherent
systemd package cohorts `255.4-1ubuntu8.18` and `255.4-1ubuntu8.19`.
A selected cohort applies to both required NSS/PAM packages and every installed
`systemd`, `libsystemd-shared`, `libsystemd0` and `libudev1` member. Mixed cohorts
and unreviewed revisions remain unsupported. Other distributions keep their
existing qualification rules.

This change preserves the protected configuration, installed payload manifests,
ELF dependency/resolution checks, live daemon mappings, identity-provider and
namespace checks. Actual package versions and payload hashes remain in policy
and runtime identities. A package update is a policy change: existing qualified
renewal must archive its predecessor and obtain fresh acknowledgements. No
historical epoch or recovery receipt is reinterpreted.

## Reviewed .19 sources

Ubuntu's signed `noble-updates/InRelease` and authenticated `Sources.xz` bind the
following source archives. The archive signature was verified with Ubuntu key
`F6ECB3762474EDA9D21B7022871920D1991BC93C`. This is signed-archive authentication;
no separate verification of the standalone `.dsc` signer is claimed.

| Source file | SHA256 |
| --- | --- |
| `systemd_255.4-1ubuntu8.19.dsc` | `4a6620bfc005468d25887e815a9a4396ba9c43c0af0857d47304d2e73f779d3f` |
| `systemd_255.4-1ubuntu8.19.debian.tar.xz` | `4bfea4f297fa948369cba99a371fc104062be1f9145c822a9bc7bcc36b997e96` |
| Shared upstream archive | `96e75bd08c57ad401677456fb88ef54a9f05bb1695693013bc6ecce839640fd5` |

The fully patched `.18` and `.19` trees have identical selected
`nss-systemd.c`, `userdb.c`, `userdb-glue.c`, `core-varlink.c` and
`pam_systemd.c` sources. The twelve additional patches address resolved,
networkd and journal/btrfs behavior. Shared opening/locking helpers preserve
selected callers' existing arguments; new linked-file checks reject unlinked
journal-copy sources. No new process attachment, cgroup relocation, external
command launch or identity-provider selection was found in these new hunks.
This is a bounded source review, not a whole-systemd audit or native acceptance.

[Ubuntu's source changes and checksums](https://lists.ubuntu.com/archives/noble-changes/2026-November/060633.html)
provide the public change record. Existing source assumptions are documented in
[the Noble closure](loader_noble_sources.md) and `pam_candidate_sources.go`.

## Future revisions

Package revision, coherent versions and local dpkg payload checks do not prove
that unpublished code preserves the reviewed execution semantics. These two
built-in cohorts do not certify `.20` or later revisions. Independently
maintained profiles require an authenticated, bounded data contract; accepting
all newer packages would instead change the vendor-code trust boundary.
