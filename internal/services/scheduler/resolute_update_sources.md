# Resolute systemd 259.9 input profiles

Both architectures require the six matching systemd packages. The built-in
259.9 revision is `259.9-0ubuntu0.1`. Later numeric revisions on the same
line also require signed Ubuntu archive evidence for every member. The
259.5 profile keeps its original configuration. Backend labels, reader roles,
and stored identities remain unchanged.

## Limits files by package

On both architectures, `systemd` supplies `10-coredump-debian.conf` and
the optional `systemd-coredump` package supplies `20-coredump-debian.conf`
under `/etc/security/limits.d`. The 259.9 base profile requires only the
first file. If the matching optional package is installed, Fluxo requires
both files, except for the previously reviewed ARM64 layout with only the
second file. Each accepted layout pins the exact file hashes and rejects
extra entries. No executable from the optional package joins the scheduler
loader's trusted libraries.

Ubuntu's signed resolute-updates index identifies these 259.9-0ubuntu0.1
archives by SHA-256.

| Package | AMD64 | ARM64 |
| --- | --- | --- |
| `systemd` | `f4189a9737929afa8c7e9fcb3cc86ec4d93982477d272c55e67fb4e34a0a13b8` | `b1738428cc04f37a071ac8569a725d2dfd16be2d9e3d9d96f9f2093a62018807` |
| `systemd-coredump` | `5dee5837af0d3a45f67fd80cc02f6ec2c8b007e23d267d5226126f8b6715e004` | `5cd8d5eecf992f7c5cb81b73445a931fcbfe44ce51220d39f715be904cfd5786` |

## ARM64 source review and acceptance

Official Ubuntu source archives were downloaded from
https://ports.ubuntu.com/ubuntu-ports/pool/main/s/systemd/ and checked against the
SHA256/size tables in their exact HTTPS `.dsc` manifests (not a claim of `.dsc`
signature verification):

| Archive | SHA256 |
| --- | --- |
| systemd_259.5.orig.tar.gz | 80ed55a8a69c4bd1fb12a36659303372b37baf9ee224ef4f032db4b748be0f76 |
| systemd_259.5-0ubuntu3.4.debian.tar.xz | 34048bc4b67dce61835a5a959d903f912d68bb09a93ba654e6ae33410c74aaa9 |
| systemd_259.9.orig.tar.gz | 6ac77a1baf0539b835193eec46cdb1c73abb42d7f87aa977009150e9d8375757 |
| systemd_259.9-0ubuntu0.1.debian.tar.xz | c58ab8296f580f8760afc945261917fa23dfb62df8a78121a5967c5b237a24cc |

Focused review compared NSS, userdb glue/records and PAM plus their Debian patches:
NSS recursion suppression changes ELF TLS into pthread-specific integer counters;
allocation errors can return normal errors or leave the query unblocked, so this
is not described as a universal fail-closed lookup guarantee. No execution or
cgroup-attachment request is added. Group shadow packing corrects the pointer
array offset. Group/userdb matching adds a UUID filter. User record loops use the
sized string-vector helper (also present in the older Ubuntu security patch).
PAM systemd source and its applicable Debian session/device-access patches are
unchanged. Cron's pinned noninteractive stack still does not dispatch its session
relocation hook. Existing protected account/NSS/provider, manager environment,
unit/worker absence and ELF/dependency checks remain mandatory.

The current vendor `20-coredump-debian.conf` sets only soft RLIMIT_CORE to infinity
for wildcard/root identities. Its exact bytes are pinned. The ARM64 test covered this file alone and alongside the
exact `10-` file. Additional or modified fragments fail verification. No job
launch, namespace, UID/GID or cgroup policy is selected by these limit rules.
This is not a whole-systemd audit or a coredump confidentiality certification.

Runtime code remains authenticated through protected native dpkg payload metadata,
inside the existing finite vendor/administrator trust boundary. The ARM64 run 44336023958 on source 76db22b5 passes full scoped qualification,
genuine receipts, actual guarded PHP/root execution, natural drainage, tamper
refusals and a normal public-v0.4.47 installed upgrade. The current-only directory
layout is tested separately in a private mount namespace. See
[sanitized acceptance summary](../../../scripts/ci/evidence/arm64-candidate.json).
This remains local-SHA candidate transport, not public-release delivery or
independent production-security approval.
