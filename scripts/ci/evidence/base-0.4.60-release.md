# v0.4.60 staged release: native handoff blocked

**Published immutable, OFF latest. Not approved for normal installation or promotion.**

- Release: [v0.4.60](https://github.com/FabioTECH1/fluxo/releases/tag/v0.4.60), ID `461810015`.
- Exact source: `f7d6ac1efc2faae643073825bd5bc0a9697a4afb`. [Official build 46181989160](https://github.com/FabioTECH1/fluxo/actions/runs/46181989160) passed frontend/docs, full Go, both release builds, signatures, upload digests and immutability checks.
- Independent artifact verification passed: all eight actual bytes, four exact source/tag/official-hosted attestations, both ELF Go1.26.3/CGO0/all 19 pins, actual AMD version/base role/bridge v0.4.59 contract. Proof SHA256 `209e56c655dbef0e27be854195f14d59cb1c9da7c78036abf7d82599a4fbdf0a`.
- Tagged own-domain installer returned HTTP 200 and matched the signed installer digest. These are integrity/metadata results, not native installation success.

## Actual public attempt history

1. [46182431898](https://github.com/FabioTECH1/fluxo/actions/runs/46182431898): base artifact proof passed, then a stale fixture assertion expected two retired restart labels. Stopped before host preparation. The oracle was corrected to the approved current UI; immutable product bytes stayed unchanged.
2. [46182792347](https://github.com/FabioTECH1/fluxo/actions/runs/46182792347): all v0.4.55/v0.4.59/v0.4.60 public artifact proofs and all six native systemd `.19` observations passed. Reused manual predecessor preparation failed in v0.4.55 `php-repository-setup`, staged APT exit 100. No underlying APT cause was exported. No v0.4.59/v0.4.60 installation was reached.
3. [46183689746](https://github.com/FabioTECH1/fluxo/actions/runs/46183689746), fixture `b07afc8a25a68672a7f7205bd4244bf2055b2d11`: changed preparation to the normal exact signed public v0.4.55 installer with `--db-engine=none --no-redis --no-node --no-python --no-harden-ssh`. No manual user/package/service/database/authority construction. Public provenance passed, but normal v0.4.55 stopped in PHP repository setup. Bounded private external observation captured:

> E: Failed to fetch <repository:packages.sury.org> File has unexpected size (230776 != 230760). Mirror sync in progress?
> E: Some index files failed to download. They have been ignored, or old ones used instead.

APT refused the inconsistent response. No key, repository, source, package selection or trust guard was bypassed to proceed. Raw traces stayed private; only bounded, redacted APT stderr was retained. Further attempts stopped.

**Normal v0.4.55 did not finish. Public v0.4.59, current v0.4.59 rerun, public v0.4.60 and ordinary v0.4.60 update were not reached. No target epoch/ACK or data-preservation pass is claimed.** All three reports retain cleanup success and their failures in [the JSON record](base-0.4.60-release.json).

## Source scope and delivery

The base requires the exact completed v0.4.59 bridge, recognizes old v0.4.55 only to refuse legacy entry, keeps admitted v0.4.58 bases on their direct update path, and preserves original-image recovery and the existing remaining 90-second wait budget with a fresh 10-second minimum. Only reviewed coherent systemd `.18`/`.19` cohorts are supported. No external profile mechanism or speculative `.20` admission was added.

Product Go/UI/installer/module/toolpin/release-workflow bytes remain identical to immutable tag source `f7d6ac1e`; later commits contain only acceptance-fixture/evidence changes. The v0.4.59 [record](bridge-0.4.59-release.md) retains separate source-job failures and narrower positive CLI/first-epoch observations; those are not borrowed as completed public handoff proof.

Eight public files plus verification JSON were relayed in artifact 15278327084 and independently reverified; no coordinator CDN redownload loop. Artifact 15279115693 contains the same immutable bytes from the final attempt. No local VM, reboot, VPS, PHP/Node apply, application deployment, native ARM, fresh v0.4.60 or direct v0.4.58 second native case was performed. `fluxo-dev`, worktrees and old immutable releases remain untouched. The own temporary acceptance branch was removed only after all three jobs settled and its exact b07afc8a head was confirmed fully contained in the release branch; a conditional ref lease protected concurrent changes. Main remains `34e90bc6` and latest remains stable v0.4.58; neither was promoted here.

## Exact public asset tuple

| Asset | ID | Bytes | SHA256 |
| --- | --- | --- | --- |
| BRIDGE-CONTRACT.json | 805761630 | 302 | `05641ea2f20daf3d8f9118d53ebbd67ec43dd0f23a0e8b0065014521751e0c8b` |
| fluxo-linux-amd64 | 805761627 | 33607842 | `85857a9346dc3b96f714449c83bd56f92727ad1b765c15ee91030e8405893542` |
| fluxo-linux-arm64 | 805761628 | 30736546 | `1b0a4ab192dcf27f4a97ac412a2aeffede8b433563b77648ad162bbe0308a8aa` |
| fluxo-release-attestation.json | 805761634 | 10749 | `e34f67185573bc2959e20b92b81e827f3f38ef6e9783a5c4b732d4395ddd365e` |
| install.sh | 805761631 | 225173 | `e0473cb3b07b8cd61771a53aa2e934d803296275f65ecb0b667b9db4ef635e7f` |
| LICENSE | 805761629 | 34523 | `0d96a4ff68ad6d4b6f1f30f713b18d5184912ba8dd389f86aa7710db079abcb0` |
| SHA256SUMS | 805761639 | 491 | `71b7105be43b35ca9d0261f56ecc2adc51888d900e9bb98b51bde653c534ade5` |
| TOOLCHAIN-VERSIONS | 805761632 | 1174 | `44f01e9aca87072202187331c43d8d56cf79e781f9f39356de57528b3dc84e1e` |

The remaining gate is coherent external repository metadata followed by separately authorized completion of the exact public route. This record grants no promotion waiver or readiness recommendation.
