# Where is the thread-summary command? Refs checked on the remote

Checked on 2026-12-15 for issue #68, which was re-filed from #55 ("Check a
member's live permissions before the bot reads a thread"). #55 refers to a
reviewed thread-summary command. The two refs that run had locally (its
own branch and `origin/main`) both pointed to `f4bc0d9`, and neither holds
that command. This record checks every ref the configured remote
advertises.

- Remote: `origin`, `https://github.com/bromigos-org/PC-Principal.git`
  (the only remote configured).
- Remote HEAD: `refs/heads/main` at `4d3d886`.
- This record changes no code. It only lists what was checked and what was
  found.

## Verdict

**No match was found in the refs checked.** No branch, tag, pull-request
ref or other ref the remote advertised on 2026-12-15 contains a
thread-summary command. So this record cannot give a fetchable commit, a
handler path, where such a command reads thread history, or where it posts
the summary.

The hey and moderation handlers are not substitutes for the thread-summary
command. They were ruled out, not used in its place:

- hey: `internal/commands/hey.go`, `internal/commands/hey_thread.go`.
- moderation: `internal/commands/moderation.go`,
  `internal/commands/moderator.go`, `internal/commands/delete.go`.

## Branches

`git ls-remote --heads --tags origin` listed these branch refs:

| Ref | Commit | Thread-summary command |
|---|---|---|
| `refs/heads/audit/dev-config-paths` | `798c667` | none |
| `refs/heads/brodec/gateway-adapter` | `ed09d5d` | none |
| `refs/heads/core/platform-neutral-conversation` | `f208d01` | none |
| `refs/heads/fix/moderator-command-permissions` | `4ac98bd` | none |
| `refs/heads/fix/reasoning-tool-call-shape` | `f39e427` | none |
| `refs/heads/fix/vent-forum-anonymity` | `43b371c` | none |
| `refs/heads/main` | `4d3d886` | none |
| `refs/heads/upgrade/go-and-reliability` | `236562d` | none |

## Tags

The remote advertised no tags.

## Other refs checked as well

`git ls-remote origin` also lists refs outside branches and tags. All of
them were fetched and searched the same way:

- `refs/ghost/bromigos/PC-Principal/issue-65/1` at `bbb7109`: none.
- 52 pull-request heads, `refs/pull/<n>/head` for n = 1 to 46, 52, 53, 54,
  61, 64 and 67: none.
  - #38 to #67 have the current layout (`internal/commands/registry.go`).
  - #1 to #37 are the older bot. Its commands are a `switch` over `help`,
    `ping`, `mpost` and `mdelete`.

## How it was checked

From the repository root, on 2026-12-15:

1. `git ls-remote origin` listed every advertised ref (62 lines, counting
   `HEAD`).
2. `git fetch origin '+refs/heads/*:refs/remotes/origin/*' '+refs/pull/*/head:refs/remotes/pr/*' '+refs/ghost/*:refs/remotes/ghost/*'`
   fetched all of them.
3. On each fetched ref:
   - The registered commands, from `git grep -o -E 'register\("[a-zA-Z_-]+"' <ref> -- '*.go'`.
     Every ref with the current layout registers exactly `chat`, `help`,
     `hey`, `mdelete`, `mpost`, `ping`, plus `pctest`, which only a test
     registers (`internal/commands/messages_test.go:17`).
   - The older bot's `case "<name>"` commands, for #1 to #37.
   - Files named after a summary: `git ls-tree -r --name-only <ref> | grep -i -E 'summar|recap|tldr|digest'`.
     There were none.
   - Non-test Go code mentioning `summar`, `recap` or `tldr`. The only hits
     are history backfill's and memory ingestion's own counters
     (`internal/backfill/worker.go:30`, `internal/memory/batch.go:60`,
     `internal/run/backfill.go`, `internal/run/startup_snapshot.go`). None
     is a command.
4. Every commit message on every fetched ref (275 commits):
   `git log --all -i -E --grep='summar|recap|tldr'` matched nothing.

## Related code that does exist

The thread-history permission guard that #55 wanted wired into the
thread-summary command is on `main`:

- `internal/commands/thread_history_guard.go:44`: `guardedThreadHistory`.
- `internal/commands/thread_history_access.go:18`: `fetchAuthorizedThreadHistory`.

On every ref checked, only tests call `guardedThreadHistory`. No command
calls it yet.

## What this leaves open

The thread-summary command #55 describes is not on this remote. It may live
in another repository or a fork, or it may never have been pushed. Only the
person who filed #55 can say where it is.
