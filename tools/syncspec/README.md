# Updating the spec mirror

Renovate tracks `WebAssembly/component-model` on `main` in `testdata/spec/UPSTREAM.txt`.
On PRs that change the commit, autofix.ci refreshes the mirror.

To sync locally, run `go run ./tools/syncspec` and then `go generate ./testdata`.
Publication and fixture generation use the same exclusive directory lock.
If another operation is active, wait for it to finish and retry. Keep pin
edits and independent readers such as test runs outside this window.

Archive validation precedes publication. Ordinary rename errors trigger
rollback. A crash or failed restore can leave a partial mirror. Publication
uses several renames and offers no crash-atomic snapshot.

## Recovery

1. Stop all sync and generation processes. Copy the entire affected directory
   outside the checkout, including metadata and hidden staging and backup
   directories. Preserve any local edits separately.
2. Restore the complete tracked mirror from a known good revision in a fresh
   checkout. A leftover backup alone may be incomplete after cleanup.
3. Reapply the intended pin and skip manifest, rerun sync, inspect the diff
   and regenerate. Replace the damaged checkout only after verifying the result.
   Never remove a lock while another process could still own it.
