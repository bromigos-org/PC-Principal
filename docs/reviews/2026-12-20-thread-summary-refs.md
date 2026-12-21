# Where is the thread-summary command? Refs checked again on 2026-12-20

Checked on 2026-12-20 for issue #81, the rest of #68 ("Identify the
thread-summary command's source"). #81 points out that the refs the earlier
run had locally both pointed to `f4bc0d9`, which does not rule out a
fetchable ref on the remote. `docs/reviews/2026-12-15-thread-summary-refs.md`
checked the remote on 2026-12-15. This record checks every ref the
configured remote advertised on 2026-12-20, including the refs added since then.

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
The 57 pull-request heads from the 2026-12-20 inventory are listed below.
Their commit IDs were checked against the 2026-12-21 advertisement. Heads
#69, #71, #76, #77 and #79 were new since 2026-12-15.

| Ref | Commit | Thread-summary command |
|---|---|---|
| `refs/pull/1/head` | `739246c` | none |
| `refs/pull/2/head` | `0676431` | none |
| `refs/pull/3/head` | `e7eaff9` | none |
| `refs/pull/4/head` | `c9f20be` | none |
| `refs/pull/5/head` | `475686f` | none |
| `refs/pull/6/head` | `c560d81` | none |
| `refs/pull/7/head` | `c43cc8f` | none |
| `refs/pull/8/head` | `4171f7f` | none |
| `refs/pull/9/head` | `ec86a1b` | none |
| `refs/pull/10/head` | `1132d9a` | none |
| `refs/pull/11/head` | `f1679a0` | none |
| `refs/pull/12/head` | `990ddae` | none |
| `refs/pull/13/head` | `c44bc8f` | none |
| `refs/pull/14/head` | `7c720b8` | none |
| `refs/pull/15/head` | `0a713ec` | none |
| `refs/pull/16/head` | `95ee453` | none |
| `refs/pull/17/head` | `b030e00` | none |
| `refs/pull/18/head` | `2caa73e` | none |
| `refs/pull/19/head` | `60a1e4c` | none |
| `refs/pull/20/head` | `00aa1e4` | none |
| `refs/pull/21/head` | `0d0c741` | none |
| `refs/pull/22/head` | `25b916c` | none |
| `refs/pull/23/head` | `54ac3da` | none |
| `refs/pull/24/head` | `419f5be` | none |
| `refs/pull/25/head` | `44998ac` | none |
| `refs/pull/26/head` | `2de6afe` | none |
| `refs/pull/27/head` | `1afc2d2` | none |
| `refs/pull/28/head` | `579405f` | none |
| `refs/pull/29/head` | `6afc8cf` | none |
| `refs/pull/30/head` | `9425626` | none |
| `refs/pull/31/head` | `f2d766c` | none |
| `refs/pull/32/head` | `082a99f` | none |
| `refs/pull/33/head` | `a0e8d2e` | none |
| `refs/pull/34/head` | `1b7a06f` | none |
| `refs/pull/35/head` | `76042aa` | none |
| `refs/pull/36/head` | `39131df` | none |
| `refs/pull/37/head` | `7746024` | none |
| `refs/pull/38/head` | `d9c71ba` | none |
| `refs/pull/39/head` | `d193791` | none |
| `refs/pull/40/head` | `798c667` | none |
| `refs/pull/41/head` | `236562d` | none |
| `refs/pull/42/head` | `f208d01` | none |
| `refs/pull/43/head` | `ed09d5d` | none |
| `refs/pull/44/head` | `f39e427` | none |
| `refs/pull/45/head` | `43b371c` | none |
| `refs/pull/46/head` | `4ac98bd` | none |
| `refs/pull/52/head` | `52e5697` | none |
| `refs/pull/53/head` | `658f011` | none |
| `refs/pull/54/head` | `0bd924e` | none |
| `refs/pull/61/head` | `e3bfc4e` | none |
| `refs/pull/64/head` | `f70e3bf` | none |
| `refs/pull/67/head` | `f9cb26f` | none |
| `refs/pull/69/head` | `c62b826` | none |
| `refs/pull/71/head` | `5193c1e` | none |
| `refs/pull/76/head` | `a943d4f` | none |
| `refs/pull/77/head` | `7bd71d4` | none |
| `refs/pull/79/head` | `aaf2ea4` | none |

Heads #38 onward use `internal/commands/registry.go`. In heads #1 through
#37, the older bot dispatches via a switch. Across those switches, the
command names are `help`, `ping`, `mpost` and `mdelete`.

## Advertisement rechecked on 2026-12-21

`git ls-remote --symref origin` showed 68 refs plus `HEAD`, which still
points to `refs/heads/main`. No tags appeared. All entries above were
advertised again, with these changes:

| Ref | Commit | Thread-summary command |
|---|---|---|
| `refs/heads/main` (moved) | `83848cf` | none |
| `refs/pull/82/head` (added) | `cd10aae` | none |
| `refs/pull/85/head` (added) | `62fa13c` | none |

All 68 fetched commit IDs matched the advertisement. Repeating the source
search below found the same command registrations and no thread-summary
source. The three changed or added tips use the current command registry.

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

## Source recovery

VECTOR's 2026-12-20 decision narrowed #81 to this ref inventory and verdict.
Recovery of the reviewed source is separate work.
