> Later qualification: the exact public v0.4.59 → v0.4.61 route passed on Ubuntu24.04 AMD64/.19 in [run46197859978](https://github.com/FabioTECH1/fluxo/actions/runs/46197859978). See [the new public record](base-0.4.61-release.md). The original failures and narrower observations below remain unchanged as historical results.

# Compatibility bridge v0.4.59

Published immutable and off latest from `df30e32a3bfbcbcc0ddd5013a6aa1868b39e4003`.
[Official build 46181110979](https://github.com/FabioTECH1/fluxo/actions/runs/46181110979)
passed. All eight public files, four exact source/tag/hosted-workflow attestations,
both Go 1.26.3 CGO-free architectures and all 19 release pins passed independent
cached-byte verification. The tagged installer through fluxo.fabiotech.dev
returned HTTP 200 and matched the signed installer.

The bridge supports reviewed coherent Noble systemd `.18` and `.19` packages.
It requires actual loader verification before completion, including zero jobs.
Other package/configuration, live-code, history, receipt and recovery checks remain.
Ubuntu `.20` source returned 404 in the checked public archives; it is not admitted.
No independently maintained profile issuer or new background service was added.

## Native source observations and remaining gate

Both source attempts reproduced authentic public v0.4.55's `.19` refusal and
premature completion. Source-candidate upgrades completed in 78.687s and 51.910s.
The second run's actual production CLI reported a qualified backend and a real
published loader epoch with equal saved/current providers. These are source/image
observations, not exact-public release acceptance.

Both whole jobs failed in their separate observer: the first used a stricter
nonproduction Noble inspection path; the second incorrectly required a group
label omitted by the historical Noble identity. Both failures and successful
cleanup are retained in the JSON. The corrected observer is not claimed executed.
Production Go/installer sources did not change for those observer corrections.

The final exact-public gate is blocked in the original public v0.4.55 installer,
before either new release is installed. Run 46183689746 captured actual Sury APT
stderr: the index response was 230,776 bytes while repository metadata expected
230,760. APT refused it with exit 100; cleanup passed. Earlier public fixture
attempts and their distinct causes are retained in the base release record.
No unchanged retry or trust/key/repository bypass is authorized by this result.

This record does not claim public handoff acceptance, native ARM `.19`, live
runtime updates or customer VPS acceptance. Both new releases remain off latest.
Main, latest, old assets and local VMs are unchanged.
