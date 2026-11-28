# Restart dismissal source qualification

Source: `3915d411167683ee792f2313140032d65e563851` on `release/base-0.4.60`. This is an unreleased follow-up; published v0.4.60 remains at `f7d6ac1efc2faae643073825bd5bc0a9697a4afb` and does not contain this fix.

A failed status read previously changed a completed result into reconnecting progress, invalidating its dismissal and recreating the loading toast on app reload/navigation. Dismissal now stays tied to the confirmed request and returned boot. Fresh observed service changes invalidate that dismissal; a different server-recorded restart is tracked separately. Actual restart-required state, connection/session diagnostics and fresh confirmation guards remain intact.

Three new regressions first failed on the original source. After the fix, all 193 UI TAP tests plus 8 console checks passed, as did dashboard typecheck/build and the full site/demo/docs build. Coverage includes app reload after a disconnected read, shared notice remount, temporary failures, expired sessions, actual service failures and fresh pre-submission checks. See the companion JSON for exact log hashes and paths.

No backend/API change, VM/VPS action or native reboot was performed. No tag, official build, immutable asset replacement, main merge or latest promotion occurred. The original public upgrade gate remains blocked by the independently recorded Sury mismatch. Distributing this fix requires a new release tag; existing v0.4.60 assets must remain unchanged.
