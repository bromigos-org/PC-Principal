# Where is the thread-summary command? Refs checked again on 2026-12-20

Checked on 2026-12-20 for issue #81, the rest of #68 ("Identify the
thread-summary command's source"). #81 points out that the refs the earlier
run had locally both pointed to `f4bc0d9`, which does not rule out a
fetchable ref on the remote. `docs/reviews/2026-12-15-thread-summary-refs.md`
checked the remote on 2026-12-15. This record checks every ref the
configured remote advertises today, including the refs added since then.

- Remote: `origin`, `https://github.com/bromigos-org/PC-Principal.git`
  (the only remote configured).
- Remote HEAD: `refs/heads/main` at `f7c1d40`.
- This record changes no code. It only lists what was checked and what was
  found.

## Verdict

**No match was found in the refs checked.** No branch, tag, pull-request
ref or other ref the remote advertised on 2026-12-20 contains a
thread-summary command. So this record cannot give a fetchable commit, a
handler path, where such a command reads thread history, or where it posts
the summary.

The hey and moderation handlers are not substitutes for the thread-summary
command. They were ruled out, not used in its place:

- hey: `internal/commands/hey.go`, `internal/commands/hey_thread.go`.
- moderation: `internal/commands/moderation.go`,
  `internal/commands/moderator.go`, `internal/commands/delete.go`.

## Branches

`git ls-remote --heads origin` listed these branch refs:

| Ref | Commit | Thread-summary command |
|---|---|---|
| `refs/heads/audit/dev-config-paths` | `798c667` | none |
| `refs/heads/brodec/gateway-adapter` | `ed09d5d` | none |
| `refs/heads/core/platform-neutral-conversation` | `f208d01` | none |
| `refs/heads/fix/moderator-command-permissions` | `4ac98bd` | none |
| `refs/heads/fix/reasoning-tool-call-shape` | `f39e427` | none |
| `refs/heads/fix/vent-forum-anonymity` | `43b371c` | none |
| `refs/heads/main` | `f7c1d40` | none |
| `refs/heads/upgrade/go-and-reliability` | `236562d` | none |

Only `refs/heads/main` moved since 2026-12-15 (it was `4d3d886`). The
other seven are at the same commits as then.

## Tags

The remote advertised no tags (`git ls-remote --tags origin` printed
nothing).

## Other refs checked as well

`git ls-remote origin` also lists refs outside branches and tags. All of
them were fetched and searched the same way:

- `refs/ghost/bromigos/PC-Principal/issue-65/1` at `bbb7109`: none.
- 57 pull-request heads, `refs/pull/<n>/head` for n = 1 to 46, 52, 53, 54,
  61, 64, 67, 69, 71, 76, 77 and 79: none.
  - New since 2026-12-15: `refs/pull/69/head` at `c62b826`,
    `refs/pull/71/head` at `5193c1e`, `refs/pull/76/head` at `a943d4f`,
    `refs/pull/77/head` at `7bd71d4` and `refs/pull/79/head` at `aaf2ea4`.
  - #38 to #79 have the current layout (`internal/commands/registry.go`).
  - #1 to #37 are the older bot. Its commands are a `switch` over `help`,
    `ping`, `mpost` and `mdelete`.

## How it was checked

From the repository root, on 2026-12-20:

1. `git ls-remote origin` listed every advertised ref (67 lines, counting
   `HEAD`).
2. `git fetch origin '+refs/heads/*:refs/remotes/origin/*' '+refs/pull/*/head:refs/remotes/pr/*' '+refs/ghost/*:refs/remotes/ghost/*'`
   fetched all of them (66 refs).
3. On each fetched ref:
   - The registered commands, from `git grep -o -E 'register\("[a-zA-Z_-]+"' <ref> -- '*.go'`.
     Every ref with the current layout (29 refs: the 8 branches, the ghost
     ref and pull-request heads #38 to #79) registers exactly `chat`,
     `help`, `hey`, `mdelete`, `mpost`, `ping`, plus `pctest`, which only a
     test registers (`internal/commands/messages_test.go:17`).
   - The older bot's `case "<name>"` commands, for #1 to #37.
   - Files named after a summary: `git ls-tree -r --name-only <ref> | grep -i -E 'summar|recap|tldr|digest'`.
     The only hit is the earlier record,
     `docs/reviews/2026-12-15-thread-summary-refs.md`, on `main` and on
     pull-request heads #69, #71, #76, #77 and #79. It is this check's own
     record, not a command.
   - Non-test Go code mentioning `summar`, `recap` or `tldr`. The only hits
     are history backfill's and memory ingestion's own counters
     (`internal/backfill/worker.go`, `internal/memory/batch.go`,
     `internal/run/backfill.go`, `internal/run/startup_snapshot.go`). None
     is a command.
4. Every commit message on every fetched ref (291 commits):
   `git log --remotes -i -E --grep='summar|recap|tldr'` matched only the
   three commits that added the earlier record (`6d632a2`, `cd06125`,
   `c62b826`).

## Related code that does exist

The thread-history permission guard that #55 wanted wired into the
thread-summary command is on `main`:

- `internal/commands/thread_history_guard.go:44`: `guardedThreadHistory`.
- `internal/commands/thread_history_access.go:18`: `fetchAuthorizedThreadHistory`.

On every ref checked, only tests call `guardedThreadHistory`; outside them
it only appears where it is defined. No command calls it yet.

## What this leaves open

The thread-summary command #55 describes is not on this remote, on
2026-12-20 as on 2026-12-15. It may live in another repository or a fork,
or it may never have been pushed. Only the person who filed #55 can say
where it is.
