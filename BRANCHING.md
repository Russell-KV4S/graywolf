# Branching strategy and PR #345 split plan

Status as of 2026-12-03. Branch, PR and issue states change, so check them
before acting on anything here.

## Goal

Replace the one large pull request
([#345](https://github.com/chrissnell/graywolf/pull/345)) with small,
issue-linked pull requests that the upstream maintainers can review.

| Remote | Repository | Role |
|---|---|---|
| `origin` | `Russell-KV4S/graywolf` | Our fork. All pushes go here. |
| `upstream` | `chrissnell/graywolf` | The real project. Changes arrive only by PR. |

## Branches

```
upstream/main
 |
 +--> fix/* feat/* chore/*        one change each --> PR to upstream
 |
 +--> feature/aprs-bulletin-board     frozen PR #345 branch (do not add fork work)
        |
        +--> local/aprs-fi-link       fork release branch (origin only, v* tags & desktop, never upstream)
```

| Branch | Cut from | Purpose | Pushed? |
|---|---|---|---|
| `fix/*`, `feat/*`, `chore/*` | `upstream/main` | One upstream PR each | Yes, to `origin` |
| `feature/aprs-bulletin-board` | long-lived (frozen) | Legacy PR #345 snapshot (`78d7cb92`); source material for split PRs | Frozen at `78d7cb92` |
| `local/aprs-fi-link` | `feature/aprs-bulletin-board` | Personal `aprs.fi` links + fork features; GitHub `v*` releases and desktop builds | `origin` only (**never** upstream) |
| `main` | -- | Stale and unused. Leave it alone. | No |

## Rules

1. Cut every upstream-bound branch from `upstream/main`, never from the
   integration branch, `main` or the fork release branch.
2. One logical change per branch and per PR.
3. Open or find an issue first. Wait for a maintainer's yes before building a
   new feature. Bug fixes can be sent without waiting.
4. Do not change `VERSION`, Cargo or AUR versions, or
   `pkg/releasenotes/notes.yaml` in an upstream PR.
5. Once review has started, add commits. Merge `upstream/main` in if needed;
   do not rebase or force-push upstream-reviewed branches.
6. Nothing from `local/aprs-fi-link` is merged, cherry-picked or PR'd into
   `upstream` or `feature/aprs-bulletin-board` (it pushes only to `origin` for
   personal fork releases).
7. Ask before every public action: push, PR, issue or comment.
8. Post held issues a couple at a time. There are two volunteer maintainers.

The draft `CONTRIBUTING.md` on upstream's `docs/contributing` branch is the
basis for rules 2-5. It is not adopted on `upstream/main` yet.

## Building one split PR

The integration branch history cannot be cherry-picked cleanly, so copy the
finished code rather than the commits.

```sh
git fetch upstream
git switch -c feat/<topic> upstream/main

# files that belong wholly to this change
git checkout feature/aprs-bulletin-board -- <paths>
```

Then:

- Apply only the relevant hunks to shared files by hand: `models.go`,
  `migrate.go`, `wiring.go`, `app.go`, `LiveMapV2.svelte`, `Sidebar.svelte`,
  `App.svelte`, `docs/wiki/code-map.md`, `docs/wiki/invariants.md`.
- Regenerate the swagger files (`./scratch/bin/swag.exe`, exact `v1.16.4` — never global `swag` `v1.16.6` which emits `"format": "int32"` drift; then `tagify --strict` and `idlint`) and `api.d.ts`. Do not copy them.
- Use the next free migration number and invariant number at submit time.
- Update the wiki and handbook for this change only.
- Run the Go and web tests. Mark browser checks done only if they were done.
- Title the PR `area: imperative summary (GH #NNN)` and put `Closes #NNN` in
  the body.

```sh
git push -u origin feat/<topic>
gh pr create -R chrissnell/graywolf --base main --head Russell-KV4S:feat/<topic>
```

## The split

### Merged

| PR | Issue | Change |
|---|---|---|
| #608 | #607 | Device-ID table resync and generator script |
| #611 | #609 | Unread badge clears on read |

### Open, awaiting review

| PR | Issue | Branch | State |
|---|---|---|---|
| #669 | #610 | `fix/messages-duplicate-echo` | CI green, mergeable. Maintainer question on #610 answered 11-07. |
| #670 | #632 | `feat/messages-retry-interval` | CI green, mergeable |
| #702 | related #549 | `feat/aprs-ota` | Open on `chrissnell/graywolf`; merged into `local/aprs-fi-link` + `main` (`v0.14.22`, `526ea619`). |
| #692 | — | `docs/readme-download-guide` | CI green, mergeable |
| #693 | — | `fix/night-theme-dim-contrast` | CI green, mergeable |
| #694 | — | `fix/ci-nsis-install-retry` | CI green, mergeable |
| #695 | — | `fix/kiss-channel-stats-merge` | CI green, mergeable |
| #696 | — | `fix/uvpro-bluetooth-kiss` | CI green, mergeable |
| #697 | — | `fix/android-ime-keyboard-overlap` | CI green, mergeable |
| #698 | — | `fix/android-shutdown-and-notification` | CI green, mergeable |
| #699 | — | `feat/tactical-callsign-phone-and-rf-only` | CI green, mergeable |
| #700 | — | `feat/windows-exe-icon` | CI green, mergeable |
| #701 | — | `feat/map-recenter-and-view-radius` | CI green, mergeable |
| #703 | — | `feat/storage-backup-restore` | CI green, mergeable |
| #704 | — | `feat/mice-status-and-device-id` | CI green, mergeable |
| #705 | Closes #504 | `feat/bulletin-board` | CI green, mergeable |
| #706 | — | `feat/android-battery-optimizations` | CI green, mergeable |
| #707 | — | `feat/in-app-updates` | CI green, mergeable |
| #708 | GH #498 | `feat/notifications-suite` | CI green, mergeable |
| #709 | — | `feat/android-auto-wear-and-native-notify` | CI green, mergeable; tolerates absent optional endpoints (`/api/bulletins`, `/api/stations/favorites`, `/api/stations/exclusions`) |
| #710 | — | `feat/encrypted-cross-device-sync` | CI green, mergeable; standalone scope (bulletins/favorites/exclusions/tactical `rf_only`/Mic-E device sync hooks deferred; self-contained Android pre-stop flush) |

### Split completion

All non-`aprs.fi` items from `#345` and `local/aprs-fi-link` were submitted in `#692`–`#701` and `#703`–`#710`, and `#345` was closed on 2026-12-03.

### Carry these into the right PR

Easy to lose when copying hunks:

| Code | Goes with |
|---|---|
| `MessageThread` "rebuild observer on thread switch" effect | Notifications |
| `LookupMicEDevice` use in `pkg/webapi/packets.go` | Device and status popup |
| `historydb` StatusCode `-1` guard | Device and status popup |

### Fork only, never sent upstream

- `VERSION`, Cargo, AUR, release notes and the installation page version string
- The goreleaser GHCR owner change
- `docs/superpowers/*`
- The `graywolf.exe` line in `.gitignore`
- The Vite proxy target change
- The `aprs.fi` links, `aprs.fi` message backfill (`pkg/aprsfi`) and fork-only releases on `local/aprs-fi-link`
- This file

## Keeping branches current

```sh
git fetch upstream
git switch local/aprs-fi-link
git merge upstream/main          # merge upstream changes into the fork release branch
# test, deploy desktop install, push origin local/aprs-fi-link, and tag v* if releasing
```

Leave `feature/aprs-bulletin-board` frozen at `78d7cb92` (the PR #345 baseline) so #345 stops growing.

When a split PR **merges**: delete its branch locally and on `origin`, then sync `local/aprs-fi-link` with `upstream/main` (preferring upstream's version where it overlaps, keeping fork-only extras).

When a piece is **declined**: keep it on `local/aprs-fi-link` only and mark it here.

## Closing #345

Closed `#345` on 2026-12-03 once all 18 standalone replacement PRs (`#692`–`#701`, `#703`–`#710`) were open and CI-green. `feature/aprs-bulletin-board` remains frozen at `78d7cb92` for reference; personal `aprs.fi` links and fork releases remain isolated on `local/aprs-fi-link`.
