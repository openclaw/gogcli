# Resumable Docs snapshots

```sh
gog docs fetch --ids-file docs.txt --output-dir snapshots --json
gog docs fetch --ids-file docs.txt --output-dir snapshots --refresh --json
```

Put one document ID or Google Docs URL per line; blank lines and duplicate IDs are ignored. Use `--ids-file -` for stdin. Use an output filesystem with hard links for atomic, no-clobber publication. Each successful GET requests all tab content and atomically saves `<documentId>.json`. Choose a trusted, private directory that only your user can read or modify. Check inherited permissions first, including ACLs on macOS and Windows. The command relies on you to exclude other users and shared sync services. On Unix it also checks ownership and rejects group or other access on the directory and cached files. It creates directories with mode 0700 and files with mode 0600. On Windows, the directory and files must be owned by the current user (or local administrators when elevated) and grants are limited to that user, local administrators and SYSTEM.

Snapshots contain source URL, account, OAuth client, document title, revision, fetch time, and every tab's ID, title, and plain body text, including nested tabs. Headers, footers, footnotes and pending suggestions are excluded. The command prints a compact per-document result instead of document bodies. It does not perform text analysis.

By default, valid successful snapshots for the same document/account/client are reused without a network request. These are historical snapshots, not freshness or current-access checks: use `--refresh` to fetch current content. Existing unrecognized, corrupt, symlinked, or identity-mismatched destinations are preserved and reported as conflicts, even with `--refresh`; choose another output directory. Direct access-token and ADC authentication cannot establish a cache principal, even when given an account label, so their snapshots are never reused or replaced. Their files carry `reusable: false`, so a subsequent OAuth run also cannot reuse or replace them. Use a fresh output directory for each such run. A failed fetch leaves the previous snapshot intact. If the directory sync fails after publication, check the file before retrying.

Individual fetch failures do not stop the remaining list. The final result reports failures and returns nonzero; rerunning the same list reuses successes and retries missing snapshots. `--dry-run` validates IDs and prints the plan without authentication or local/remote writes. Treat snapshot directories as private document content and exclude them from version control.
