# Code review findings — Zunft

Review of the latest `main` (5c5232a, 2026-12-19), backend and frontend included, done as a
read-through review at the latest state, then **acted on**: every finding below was fixed in the
same session, verified by the full test suites and a live E2E on a fresh database. See
§7 "Resolution" for what was done per area and what is deliberately left open.

Findings are grouped by area, each with severity (high / medium / low), a file reference,
the issue and a concrete suggestion. The overall picture is *good*: this is a carefully built,
well-documented codebase. Almost everything below is polish, a drift-prone seam, or an
invariant that is kept by hand today.

**Sections:** 1 Backend core · 1a AGENTS.md · 2 Backend agents · 3 Frontend · 3a Frontend look
& feel · 4 Backend plumbing · 5 Docs · 6 Summary · 7 Resolution (what was fixed).

<details>
<summary>The headline themes (details per finding)</summary>

- **Duplication with drift is the dominant smell.** The slot-starting sweeps, the evidence
  recorders, ticket creation, run-start auditing, truncation helpers, and the severity/state/
  verdict + role maps each exist in several copies with subtly different behaviour (file-size
  caps 2/4/64 MB; byte- vs rune-safe truncation; identity-map status). Every one of these
  *has already diverged*, so it's not theoretical.
- **The layering is mostly honoured, with a few real tears:** `runs` holds a concrete
  `*jira.Service` in its otherwise hook-driven briefing; `compactor → audit` (for a generic
  text helper); `cases → agents` (into the composition root, for a struct name).
- **Machine semantics in English prose:** relation ordering/matching depends on
  `strings.HasPrefix("calls this repository", …)`; the `"auditor:"` detector prefix is a raw
  literal in five packages and one SQL file.
- **The main UI screen is a 1300-line monolith** with four drifted copies of its queue table,
  and the dashboard/case queries return far more than the pages show while polling
  unconditionally.
- **One dead-code/tooling matter is urgent-adjacent:** `&& true` guards in two keyboard
  handlers, and `rand.Read` errors ignored in token/OIDC generation.

</details>

---

## 1. Backend — core (`runs`, `agents`, `worker`, `api`, `core`, `live`, `auth`, `config`, `cmd`)

### [HIGH] The runs core hard-couples to Jira for its briefing
- **File(s):** `internal/runs/runs.go:29,74-87` (the `jira *jira.Service` field, `WithJira`), `internal/runs/briefing.go:121-125,167-186` (`briefIssues`, "step 9d")
- **Issue:** `internal/runs` is the documented shared core (D107: "the core knows no agent"), and every other thing the core needs from above comes in as a neutral hook (`WithSummaries` interface, `WithReads`/`WithDependencies` function literals). Jira breaks that: the core stores a concrete `*jira.Service`, and the briefing carries Jira-specific logic (issue-ID mention scraping, `get_jira_issue` tool name, `briefingIssueSize`). The next issue tracker (e.g. GitHub issues) forces a change to the shared core.
- **Suggestion:** Turn it into the same hook style as the rest: `WithIssues(fn func(ctx, title, desc, head string) (text, hint string, err error))` or a tiny interface, implemented in `cmd/zunft/wiring.go` over the Jira service. `runs` then imports no concrete source, and `jira_integration_test.go` moves out of `runs`.

### [MEDIUM] Two mechanisms write the same worker heartbeat; one is redundant
- **File(s):** `internal/worker/worker.go:113-127,207-214` (periodic River `HeartbeatArgs` job) vs `:411-424` (the per-process goroutine)
- **Issue:** Every worker both registers a periodic River job *and* runs a goroutine that upserts the identical row on the same schedule. One of the two fully covers the need; the other adds duplicate inserts on the always-on hot path and a second explanation of the same thing — a "patch instead of replace" smell.
- **Suggestion:** Keep one mechanism: delete `heartbeatWorker`/`HeartbeatArgs` and its periodic job (the goroutine already runs on start and per-interval), or drop the goroutine if the River job is the wanted one. One mechanism, one comment.

### [MEDIUM] Machine-readable semantics encoded in English relation strings, parsed back by string matching
- **File(s):** `internal/runs/reads.go:73-79` (sorts "caller" by `strings.HasPrefix(Relation, "calls this repository")`); `internal/relations/relations.go:179-181,702-705,779` (`strings.Contains` on the same wording)
- **Issue:** Relations are stored as human-friendly sentences ("payments/billing-api calls this repository") and then *program logic in two packages* matches/orders on the exact copy. Rewording the user-facing text silently changes which repository a run reads first and whether a relation counts. No type, no compiler.
- **Suggestion:** Carry a typed rank/kind on the relation (`ReadRepo.RelationKind` enum computed in `relations` next to the text, or stored in the row); keep the English line for prompts and UI only.

### [MEDIUM] `api.Services` mixes API deps with whole HTTP handlers, and `serve()` mutates it afterwards
- **File(s):** `internal/api/api.go:107-150` (`Services` with `GitHubWebhook`, `ModelEndpoint`, `Threads`, `Briefings`, `Sessions`); `cmd/zunft/main.go:190` (`svc.Sessions = sm` inside router setup)
- **Issue:** The "services" struct is really the contract for the whole server process: half its fields are mounted outside the API (`/webhooks/github`, `/v1/*`, `/api/chat/ask`, `/mcp`), and logout only works because `serve()` reaches into the value it was passed and sets `Sessions` mid-registration. A hidden ordering dependency (`apiServices` builds → `serve` mutates → `api.Register` reads) and a blurred package boundary.
- **Suggestion:** Keep `api.Services` as "things the API handlers call"; pass webhooks/model endpoint/threads/briefings to `serve()` separately. Set `Sessions` in `apiServices`/`NewOIDC`, not by mutating a caller's struct.

### [MEDIUM] `worker.Deps` (35+ fields) registers workers by nil-checks with implicit invariants
- **File(s):** `internal/worker/worker.go:41-102` (`Deps`), `:221-308` (`if d.Runs != nil { AddWorker(…18 workers) }`, `if d.Cases/Pulls/… != nil`)
- **Issue:** The whole worker's behaviour is a chain of nil-checks; `d.Runs != nil` registers ~18 workers that blindly dereference `d.QA`, `d.Engineer`, `d.Indexer`, `d.Audit`, `d.Outbox`, `d.Backend`, `d.Cache`. Nothing enforces that a non-nil `Runs` implies the rest of the set — a future change fails only at job-run time in production.
- **Suggestion:** Group the fields into small per-domain job structs, each with its own `register(...)`; validate once at `New`/`Run` and fail fast with a clear error.

### [MEDIUM] Three transaction styles for the same "end a run" shape
- **File(s):** `internal/runs/runs.go:256-308,337-353` (`Finish` via `dbq.InTx`, `Cancel` via `pgx.BeginFunc`, `Stop` with caller tx, `ExpireOverdue` via `dbq.InTx`)
- **Issue:** Four call sites do the same composite — mutate the run, write the audit entry, enqueue the follow-up in one tx — with three different transaction idioms, and the audit row is written in only two of them. Drift-prone (the two already differ in error-sentinel handling).
- **Suggestion:** One shared helper (`endRun(ctx, id, actor, action, change, note)`) that opens the tx once and always does mutation + audit + `EnqueueRunEnded`; `Stop` keeps the caller-tx variant but reuses the same inner step.

### [MEDIUM] `rand.Read` errors ignored where it matters most
- **File(s):** `internal/core/tokens.go:52-53` (`_, _ = rand.Read(raw)`), `internal/auth/auth.go:122-125`, contrast `internal/runs/runs.go:357-361` (`newToken` checks the error)
- **Issue:** On the rare-but-catastrophic path where `crypto/rand` fails, personal tokens and OIDC state/nonce silently become all-zero bytes. Run tokens in the same codebase fail properly. Same operation, three implementations, inconsistent failure handling, in the security-sensitive direction.
- **Suggestion:** One shared `randomBytes(n) ([]byte, error)` (reuse the `newToken` pattern), check the error at both call sites, keep per-kind formatting (base32/prefix) local.

### [LOW] `Submit` indexes `kinds[0].Role()` — panic on an empty kinds list
- **File(s):** `internal/runs/submit.go:30-33`
- **Issue:** The error message assumes at least one Kind was passed. All current callers pass one, but zero is accepted by the signature and a new caller would get an out-of-range panic instead of a domain error.
- **Suggestion:** Guard `len(kinds) == 0` before the message and name the kind from `run.Kind()` instead of `kinds[0]` (the current wording doesn't even name the kind it refuses).

### [LOW] Config validation and use parse the same values twice
- **File(s):** `internal/config/config.go:286-291,449-464,468-482` vs `cmd/zunft/wiring.go:146,550,606-613`
- **Issue:** The same parsing (night window, timezone, dependency commands, fetch env list) runs once for validation in `Load` and again at use. The two can only diverge if someone forgets to keep them in sync.
- **Suggestion:** Cache the derived forms on `Config` at load time, so validation and use share a single parse.

### [LOW] `runs/web.go` is a grab-bag; per-URL inserts; exported mutable var
- **File(s):** `internal/runs/web.go:29-39,55-67,93` (`AddWebURLs` one INSERT per URL — up to 5000 via `ReportRepoURLs`; `var DocFiles = []string{...}` exported mutable)
- **Issue:** (a) hundreds-to-thousands of single-row inserts with no bulk/transaction; (b) the file mixes web budget, URL allowlist, guideline docs and a run-audit helper; (c) an exported mutable slice other packages iterate.
- **Suggestion:** One multi-row insert (or `CopyFrom`/unnest); split `web.go` into `webbudget.go`/`weburls.go`/`docs.go`; make `DocFiles` immutable (const-backed or a function).

### [LOW] `trim` can cut a UTF-8 rune in half into the next run's prompt
- **File(s):** `internal/runs/handover.go:130-133,159-165`
- **Issue:** Byte-offset truncation with `s[:n] + "…"` can split a multi-byte rune; the handover text is embedded in a future run's briefing and the run page.
- **Suggestion:** Truncate on a rune boundary (`[]rune` or `utf8` cutoff).

### [LOW] Kind-specific dispatch leaks into generic API handlers
- **File(s):** `internal/api/runs.go:394-400,452-465` (retry endpoint and run-item labels special-case `KindCompaction`/`KindSummary`)
- **Issue:** Per-kind routing here is scattered rather than the single documented table (kinds.go), so a new kind must remember to add its case in this file too.
- **Suggestion:** Move per-kind API decoration into the agent packages via the registry `runs.Service` already exposes (a `Labels(ctx, run)` / `Retry` on `Work`), and have the generic handler call it instead of switching on `run.Kind()`.

## 1a. Repo instructions (`AGENTS.md`)

### [MEDIUM] `AGENTS.md` still describes "consults", removed on 2026-12-18
- **File(s):** `AGENTS.md:147` ("the service catalog and consults"), `AGENTS.md:163-164` (lists `internal/…/consult` among the key packages)
- **Issue:** Commit 349fefb ("Remove consults…") deleted the consults tool, table, API and the `internal/consult` package; `docs/` and the frontend were updated, but the repo's own `AGENTS.md` — the first file a new agent/adopter reads — still names consults as a people's tool and as a package. The egress description there is also stale in detail ("name kinds … the judge, consults").
- **Suggestion:** Update the two sentences: drop "and consults" from the tools line, and remove `consult` from the key-packages line (the current egress package list is `egress`/`words`/`codeprint` + the judge).

## 2. Backend — agents (`architect`, `engineer`, `qa`, `indexer`, `audit`, `compactor`, `dependencies`, `findings`, `fixer`, `organizer`, `cases`, `briefing`)

### [HIGH] The "start runs while slots are free" sweep is copy-pasted across three agents
- **File(s):** `internal/indexer/summaries.go:597,616,682`; `internal/audit/audits.go:298,314,379`; `internal/compactor/compactor.go:119`
- **Issue:** `StartSummaries`/`fillSummarySlots`/`SummarizeNow` and `StartAudits`/`fillAuditSlots`/`AuditNow` are the same ~130-line loop twice with different names, and `Compactor.Sweep` is a third near-copy (fail orphaned first → count running → free slots → start queued-by-hand first → sweep candidates). Only the plan callback and the SQL differ. Exactly the duplication the shared `internal/runs` core exists to absorb; it is already drifting (audit's `AuditNow` degenerates to an identity map; compactor adds a retry policy the others lack).
- **Suggestion:** One slot-based starter in the core, e.g. a `runs.RunSlots{Start, Running, Queue, Due}` struct with a single `Fill(ctx, parallel, limits)` loop; indexer/audit/compactor express themselves as data (plan + queries). Highest-value dedup in the codebase.

### [HIGH] Evidence-recording closures against the repo cache are duplicated four times with three file-size caps
- **File(s):** `internal/architect/architect.go:40-66` (cap `2<<20`); `internal/indexer/catalog.go:133-154` (cap `4<<20`); `internal/compactor/compactor.go:243-264` (cap `64<<20`); `internal/audit/audit.go:50-68` (cap `64<<20`)
- **Issue:** Every agent that records a run's result re-implements the same closure: `Cache.Fresh`, `repocache.ReadFile` at a commit, split into lines, per-path memo, then `quote.Locate` plus a bespoke truncation of the found line. The same operation therefore permits 2 MB, 4 MB or 64 MB files depending on the agent, and each copy trims/quotes slightly differently when the model slips.
- **Suggestion:** One `Lines(ctx, dir, commit, path, max)` + `FindQuote(lines, line, quote) (int, string)` in `repocache`/`quote`, called by all four recorders; one cap constant.

### [HIGH] Compactor reaches into the Auditor's package for a text helper — breaks the documented dependency direction
- **File(s):** `internal/compactor/compactor.go:22,297` (`ev.Snippet, ev.SnippetStart = audit.Snippet(ls, j.Line)`)
- **Issue:** `internal/compactor` depends on `internal/audit`, but the documented layering (AGENTS.md) is `runs` ← indexer, audit, compactor, … — agents build only on the shared core. The function is a generic "lines around a line, cut to width" formatter with nothing Auditor-specific in it.
- **Suggestion:** Move `Snippet` to the shared core (next to `quote.Locate`, or as `repocache.Snippet`) so both audit and compactor use it and the edge disappears.

### [MEDIUM] `internal/cases` imports the composition root `internal/agents` just to name its `Set`
- **File(s):** `internal/cases/cases.go:20,50`
- **Issue:** `func New(pool, ag agents.Set, …)` makes a leaf read-model depend on the package that wires every agent. Not a cycle, but a layering violation in the other direction: `cases` becomes transitively coupled to the whole agent tree it is only *assembled by*. It already imports architect/audit/engineer/qa/dependencies directly, so the `agents` import exists only to name a struct.
- **Suggestion:** Define a local `deps` struct in `internal/cases` with the seven pointers; `internal/agents` stays the only place that knows how the pieces are wired.

### [MEDIUM] The `"auditor:"` detector prefix is a raw string in five Go places plus SQL
- **File(s):** `internal/audit/audit.go:90` (builds it); `audit/audits.go:489,511`, `compactor/compactor.go:89`, `compactor/compactions.go:382`, `engineer/fixes.go:61` (all `strings.TrimPrefix(f.Detector, "auditor:")`); `internal/db/queries/fixes.sql:83` (`LIKE 'auditor:%'`)
- **Issue:** An untyped literal between producers and consumers; renaming or distinguishing detectors requires touching every site, and a typo silently stops the Compactor's filter from matching anything.
- **Suggestion:** Export `const DetectorPrefix = "auditor:"` (from `internal/audit` or `internal/findings`), a `Category(detector) string` helper, use those everywhere including the SQL-variant knowledge.

### [MEDIUM] Finding evidence is unmarshaled into ad-hoc anonymous structs in five places
- **File(s):** `engineer/fixes.go:53-57`; `audit/audits.go:476-479,502-505`; `audit/checks.go:231-236`; `compactor/compactions.go:369-372,357-362`
- **Issue:** Five copies of `var ev []struct{ Path string; Line int }` decode the same stored JSON that `findings.Evidence` already defines — and many of these packages decode the real type elsewhere. The shape already grew (`Snippet`, `SnippetStart`), and the ad-hoc copies (e.g. `engineer.FixCandidates`, `compactor.briefCompaction`) can't see those fields.
- **Suggestion:** Unmarshal into `[]findings.Evidence` everywhere; map the one local struct with `Repo` onto `Evidence.Repo`.

### [MEDIUM] `Compactor.briefCompaction` re-implements `findings.Kept` with its own JSON shape
- **File(s):** `internal/compactor/compactions.go:352-366` vs `internal/findings/judgements.go:199-213`
- **Issue:** `compactor.Recorder` correctly uses `Findings.Kept`, but `briefCompaction` — same package, moments earlier in the run lifecycle — hand-rolls the same lookup with `q.KeptJudgements` and a private struct. Two entry points to the same fact can disagree.
- **Suggestion:** Call `rec.Findings.Kept(ctx, c.Findings)` in `briefCompaction` and format the returned `findings.Evidence`; drop the parallel query.

### [MEDIUM] `run.start` auditing is hand-rolled in six near-identical helpers
- **File(s):** `architect/designs.go:320`; `engineer/engineer.go:373`; `qa/requests.go:277`; `audit/audits.go:435`; `indexer/summaries.go:743`; `compactor/compactions.go:155`
- **Issue:** Every agent has a private `startX` that does `runs.Queue(...)` + `core.WriteAudit("run.start", …)` with a per-agent detail map. `runs.Queue`'s comment explicitly leaves the audit to callers, but the entry is identical except for a few keys — a new kind writes the seventh copy, and today whether a run start is audited depends on each caller remembering.
- **Suggestion:** A `runs.QueueTracked(ctx, tx, q, actor, n, extra)` in the core that queues and writes `run.start` in one call (it knows the role from `n.Kind`).

### [MEDIUM] Ticket creation is written three times (twice inside architect, once in engineer's fix path)
- **File(s):** `architect/designs.go:719-747` (the `start` loop) vs `:753-769` (`ticket`, used only by `skip`) vs `engineer/fixes.go:95-108` (`StartFix`)
- **Issue:** "InsertWorkItem + audit `work_item.create` + start the Engineer" verbatim in three places; `architect.ticket` exists solely for `skip` but restates all of `start`'s per-ticket logic. Any change to what a ticket records must be applied three times.
- **Suggestion:** One `engineer.MakeTicket(ctx, tx, q, actor, …, owner)` called from all three sites.

### [MEDIUM] `workItemFrom` loads a ticket's own PR's checks/conflicts twice
- **File(s):** `internal/engineer/engineer.go:621-650`
- **Issue:** The loop over `PullRequestsForWorkItem` (all of the ticket's PRs, its own included) already loads each PR's checks and conflicts; the following `PullRequestForWorkItem` block repeats the same two queries for the primary PR that is already in `prs`. Every work-item list/case build pays the queries twice.
- **Suggestion:** Pick the primary PR out of the `prs` slice (repo matches `wi.RepoID`, newest first) and delete the second block.

### [MEDIUM] Magic numbers and string literals that should be named
- **File(s):** `engineer/inputs.go:305,356` (`for seen := 0; seen < 50; seen++` — two different chain-walks each just know "50 is enough"); `engineer/engineer.go:662`, `engineer/conflicts.go:50`, `briefing/briefing.go:278` (`"zunft/"` branch prefix); `audit/audits.go:403` (`map[string]string{"running":"running","queued":"queued"}[…]` — an identity map papering over a missing helper that the sibling `SummarizeNow` handles with a switch)
- **Suggestion:** Name them — `engineer.BranchPrefix = "zunft/"` (shared with briefing and outbox as one symbol), a bounded chain-walk constant with a comment (or a cycle-detecting set), and `string(rows[0].Status)`.

### [MEDIUM] Truncation/elision helpers re-implemented under six different names
- **File(s):** `indexer/summaries.go:852,859` (`short`, `short8`); `audit/audit.go:137` (`short`); `engineer/prchecks.go:221` (`short`); `briefing/briefing.go:340,358` (`short`, `writer.text`); `architect/architect.go:109` (`excerpt`); `qa/splits.go:521` (`cut`); `audit/checks.go:270` (`clipText`); `qa/requests.go:213` (`clipBytes`); `engineer/engineer.go:514` (`clipTemplate`)
- **Issue:** Four copies of "first 8 chars of a SHA" and six variants of "trim to N chars/bytes + `…`" with subtly different semantics (rune-safe vs byte-safe); the 6000-char briefing cap is re-declared in `engineer.go:510`, `summaries.go:853`, `briefing.go:163`.
- **Suggestion:** One shared helper set (e.g. in `internal/core` or a new small package): `ShortSHA`, `ClipRunes(s, n)`, `ClipBytes`.

### [LOW] Sandbox checkout paths hardcoded in agent packages; the truth lives in `internal/sandbox`
- **File(s):** `architect/designs.go:1112-1115` (`placeIn`: `"/home/agent/work/repo/"`, `"home/agent/work/neighbours/"` …); `audit/checks.go:155-161` (`repoPath`); source of truth `sandbox/docker.go:76`, `sandbox/kubernetes.go:109` (`ZUNFT_RUN_DIR=/home/agent/work`)
- **Issue:** Two agents hardcode the layout the runner establishes (architect even strips a slash-less `"home/agent/work/repo/"`; audit doesn't); `architect/designs_test.go:44-56` locks it in as tested behavior. A layout change silently breaks only some agents.
- **Suggestion:** Export the layout from the runner/sandbox (`runs.SandboxHome`, `SandboxRepo`, `SandboxNeighbours`) as the single source.

### [LOW] Briefing wiring and the "serialise starts" lock pattern are re-typed per agent
- **File(s):** `architect/designs.go:895`, `engineer/engineer.go:491`, `changereview.go:240`, `compactor/compactions.go:389`, `qa/requests.go:365` (all set `b.Vars["Neighbours"]` from `ReadsText`); `indexer/summaries.go:756`, `audit/audits.go:448`, `compactor/compactions.go:342` (all set `Commit`/`DefaultBranch`); lock-key + `max(cfg.Parallel, 1)` recur at `indexer/summaries.go:591,593`, `audit/audits.go:291,293`, `compactor/compactor.go:82`, `engineer/fixes.go:41`, `compactor/compactions.go:116`
- **Issue:** The parts of a briefing every agent needs, and the advisory-lock "serialise starts across replicas" pattern, are re-typed per agent; a common briefing var added later lands in only some agents.
- **Suggestion:** Have the `runs` core pre-fill the vars every run sees (it already knows `b.Base`/`repo`, and can call `ReadsText`); one `runs.WithStartLock(ctx, tx, q, key, fn)` helper.

### [LOW] Severity ordering is re-invented per package
- **File(s):** `compactor/compactor.go:100` (`rank := map[string]int{"high":0,"medium":1,"low":2}`); `qa/splits.go:420` (`severityRank {"blocker":0,"major":1,"minor":2,"nit":3}`); judgement-status literals (`"holds"`, `"elsewhere"`, `"unsure"`, `"pending"`, `"kept"`) raw across `findings`, `compactor` and their tests
- **Suggestion:** `findings.SeverityRank(s) int` and named constants for judgement statuses, used by both packages.

## 3. Frontend (`web/src`)

### [HIGH] Work's dashboard is a ~1300-line monolith whose queue tables are copy-paste with drift
- **File(s):** `web/src/routes/(app)/work/+page.svelte` (whole file; the tables around 696–839, 987–1039)
- **Issue:** Query orchestration, the filter state machine, j/k/o keyboard handling, the "keep the selection when the queue shrinks" effect, empty states and six tab renderings all live in one component. The decision tables re-declare the `th`/`td` classes, the `tr.cursor-pointer` + inner button pattern, `data-item`/`data-sel`, `aria-current` and hover highlighting each time — they have already drifted (4 vs 6 columns). Any row-style change must be made in four places in one file, on the product's main screen.
- **Suggestion:** Extract a `QueueTable.svelte` (headers/row definition driven) used by blocking/ready/stuck/ended, and split the page into `+page.svelte` (state) + per-tab components. The file drops by roughly two thirds.

### [HIGH] The case/dashboard queries pull far more than shown and poll unconditionally
- **File(s):** `web/src/lib/queries.ts:143-159` (`casesQuery`, `caseQuery`, `designQuery`), schema `web/src/lib/api/schema.d.ts:1965-2010` (`Case` carries full tickets/changeSets/files, reviews with comment lists, finding, design versions/options/evidence)
- **Issue:** Work's lists read only gate kind/column/state/status/repos/title/summary/timestamps, but `/api/cases` returns every case with its full nested detail — refetched every 30 s plus on every SSE invalidation. `caseQuery`/`designQuery` poll every 15 s *unconditionally*, so an idle page on a closed case refetches its whole detail forever.
- **Suggestion:** A server-side list projection (`CaseSummary`) or `?summary=1` on `/api/cases`; gate the 15 s polling on an actually-open case (`refetchInterval` returning `false` unless `state === 'open'`, as `runsQuery` already does).

### [HIGH] Dead `&& true` guards in the decision keyboard handlers
- **File(s):** `web/src/lib/components/ReviewPost.svelte:117`, `web/src/lib/components/DependencyRequestDetail.svelte:45,48`
- **Issue:** `else if (e.key === 'r' && true)` / `if (e.key === 'a' && true)` — leftover scaffolding from copying `OutboxDetail`'s (real) guard. A constant condition is dead code that implies a conditionality that isn't there; lint doesn't flag `&& true`.
- **Suggestion:** Delete the tautologies; check whether `a`-ack should be blocked while the review is being edited (it can currently ack behind an open edit form).

### [MEDIUM] The A/R "ack/reject" hints are shown for every decision kind, but only ack/fix/post honor them
- **File(s):** `web/src/routes/(app)/work/+page.svelte:628-639` (hints), `web/src/lib/components/cases/GateDetail.svelte:58-75` (which kinds bind keys)
- **Issue:** The toolbar always advertises `<kbd>A</kbd> ack · <kbd>R</kbd> reject` on `tab === 'needs'`, but a selected design/question/holds/pull/dependencies decision ignores those keys; only `OutboxDetail` (ack/fix) and `ReviewPost` (post) bind them, and only when the selection is that kind. Misleading for most kinds.
- **Suggestion:** Show the hints only when the current pick's detail component actually binds A/R, or surface a "keys supported" flag from `GateDetail`.

### [MEDIUM] The agent-role list is hardcoded in (at least) four places; a new agent breaks the UI silently
- **File(s):** `web/src/lib/agents.ts:10` (`Role` union — the canonical list), `web/src/lib/components/cases/StageMark.svelte:10`, `web/src/routes/(app)/work/cases/[id]/+page.svelte:91`, `web/src/lib/cases.ts:40` (`stageColor`), `web/src/routes/(app)/guild/capacity/+page.svelte:22-28` (`roleNames`)
- **Issue:** The same six-role literal is re-typed in markup and logic; the capacity page keeps its own `roleNames` map. A seventh agent added to `agents.ts` renders with a default badge in some places (`stageColor` returns ink) and is missing from the capacity table.
- **Suggestion:** Export `agentsRole` / an `isAgentRole(role)` from `#lib/agents.ts` and use it in StageMark, the case page, `stageColor()`; move `roleNames` into agents.ts.

### [MEDIUM] Severity/state/verdict colour-and-label maps are copy-pasted under ~7 different names and shapes
- **File(s):** `work/+page.svelte:464-478`, `knowledge/findings/+page.svelte:106-115`, `lib/components/FindingDetail.svelte:103-108`, `OutboxDetail.svelte:76-85`, `cases/[id]/+page.svelte:153-162`, `runs/ReviewView.svelte:24-28`, `ReviewPost.svelte:99-103` (+ state tones inside `Head.svelte:26-37`, `TaskSection.svelte:86-91`, `ReviewSection.svelte:62-67`; verdict labels as `verdicts`, `qaVerdicts`, `verdictWords`, `verdictText`, and a *different* `verdicts` set in ReviewPost)
- **Issue:** One semantic change (e.g. a new `blocker` colour) must be found and edited in several files; the naming inconsistency makes it impossible to grep.
- **Suggestion:** Move the severity/state/verdict maps into one module (e.g. `lib/present.ts` or `format.ts`); keep ReviewPost's edit-time wordings as a second exported set.

### [MEDIUM] Findings keeps its selection and tab only in component state — unlike Work, Chat and Runs, which put them in the address
- **File(s):** `web/src/routes/(app)/knowledge/findings/+page.svelte:28,63-84` (local `tab`/`selectedId`; the `?id=` deep link works on first paint only)
- **Issue:** Every sibling split-view page commits the selection to the URL so reload/Back work; Findings deliberately does not. On a narrow window Work's finding row even navigates to `…/findings?id=…`, which only works on first paint.
- **Suggestion:** Follow the house pattern: write `?tab=…&id=…` in `select()`/`showTab()`, read it back on popstate (cf. `work/+page.svelte:234-239`).

### [MEDIUM] Every mutation re-invalidates key lists by hand; the lists are duplicated ~15× and largely redundant with the SSE layer
- **File(s):** `cases/[id]/+page.svelte:52`, `cases/TaskSection.svelte:77`, `HoldsDetail.svelte:34`, `StuckDetail.svelte:23`, `MergeWait.svelte:24`, `ReviewSection.svelte:53`, `lib/inputs.ts:20-31`, `lib/outbox.ts:5-18`, `lib/memory.ts:27-31` (…)
- **Issue:** Each action site hand-rolls `for (const key of [['case',id],['cases'],['runs'],…]) invalidate` with slightly different lists per file, while `live.ts` already invalidates exactly those prefixes on the backend's table notifications. The inline lists are duplicated and mostly redundant; when a backend table changes name/emission, `keysByTable` and every inline list drift apart silently.
- **Suggestion:** One shared `invalidate(qc, ['case','cases','runs',…])` helper used by the small set of mutation helpers, relying on SSE for the rest — deletes ~15 copies of ~8-line boilerplate.

### [MEDIUM] Repository page pulls all 500 findings and every source to show one repo's handful
- **File(s):** `web/src/routes/(app)/knowledge/repos/[id]/+page.svelte:32-44`, `web/src/lib/queries.ts:60-64`
- **Issue:** Fetches the entire findings table (limit 500, 60 s polling) and all sources, filters client-side. Wasted transfer every minute, and re-triggered on every `['findings']` invalidation from other pages.
- **Suggestion:** A per-repo findings query (`?repo=` on `/api/findings`), or derive the count from `CatalogRepo.findings` (already fetched) and fetch details on demand.

### [MEDIUM] `Segmented` claims tablist semantics without any tablist behaviour
- **File(s):** `web/src/lib/components/Segmented.svelte:20-26`
- **Issue:** `role="tablist"`/`role="tab"` is announced but there is no Left/Right/Home/End movement nor `aria-orientation`. It backs Work's six tabs, findings, runs and capacity — keyboard/AT users must click.
- **Suggestion:** Add the arrow-key contract, or use a labelled button group (`role="group"` + `aria-pressed`, as the chips already do) to match semantics to behaviour.

### [LOW] `navCounts()` has a dead `findings` getter and eagerly creates queries on both nav sites
- **File(s):** `web/src/lib/counts.svelte.ts:6-19`
- **Issue:** Only `decisions` and `review` are ever read, but `createQuery` runs eagerly for `newFindings` too, in `TopNav` (reads only `decisions`) and the Work page (reads only `review`). Dead surface that would silently grow a second 500-row fetch if the Work page ever drops its own.
- **Suggestion:** Drop the unused getter; consider lazy queries.

### [LOW] `ReviewSection` double-casts a `CaseReview` into `ReviewRequest` to reuse `reviewMode`
- **File(s):** `web/src/lib/components/cases/ReviewSection.svelte:39`, `web/src/lib/queries.ts:217-222`
- **Issue:** `reviewMode(r as unknown as ReviewRequest)` — the shapes are only nominally different, and a required field added to `ReviewRequest` would compile anyway and silently change the mode computation.
- **Suggestion:** Narrow the input type to `Pick<…, 'latestRun'|'split'>` (as `queries.ts` already does elsewhere) and drop the cast.

### [LOW] `/work/dependencies/[id]` fetches the whole dependency list to find one request
- **File(s):** `web/src/routes/(app)/work/dependencies/[id]/+page.svelte:16-17`
- **Issue:** There is no `GET /api/dependency-requests/{id}`; the page loads the entire 30 s-polled list and filters, and can't tell "gone" from "not loaded".
- **Suggestion:** Add the small `{id}` endpoint and query it directly.

### [LOW] "Sync now" uses a fixed 3 s `setTimeout` instead of reacting to the event
- **File(s):** `web/src/routes/(app)/settings/sources/+page.svelte:46-54`, `web/src/routes/(app)/knowledge/jira/+page.svelte:121-129`
- **Issue:** SSE already invalidates when the fetch finishes; the fixed timeout both races the real event (double refresh) and is wrong for fetches longer than 3 s. A hand-made polling hack in a codebase that otherwise does live updates properly.
- **Suggestion:** Rely on SSE; refresh from the mutation's own response instead of a timer.

### [LOW] `HintButton` nests a second `Tooltip.Provider` under the app's root one
- **File(s):** `web/src/lib/components/HintButton.svelte:12`, `web/src/routes/+layout.svelte:48`
- **Issue:** A nested provider per button just to change `delayDuration`; redundant config close to the render hot path, per-button inconsistent.
- **Suggestion:** Configure the delay at the root provider; keep HintButton as trigger+content.

### [LOW] `LiveBand` emits one DOM bar per capacity slot
- **File(s):** `web/src/lib/components/cases/LiveBand.svelte:50-55`
- **Issue:** A raised hard cap (24+) renders 24 bars in the always-visible band, at exactly the moment the band is busy.
- **Suggestion:** Clamp displayed bars (`Math.min(limit, 16)` + "+n" caption).

### [LOW] `wide()`/breakpoint matching is re-implemented per call in three places
- **File(s):** `web/src/routes/(app)/work/+page.svelte:294`, `web/src/routes/(app)/chat/+page.svelte:72`, `web/src/lib/split.ts:26` (`reveal`)
- **Issue:** `matchMedia('(min-width: 1024px)').matches` is re-invoked on demand; the breakpoint value exists three times (plus tailwind's own). If the breakpoint ever moves, these need editing in parallel.
- **Suggestion:** One `#lib/wide.svelte.ts` reactive store (or a `isWide()` helper) so the breakpoint lives once.

### [LOW] `live.ts` `keysByTable` couples DB table names to query keys by hand
- **File(s):** `web/src/lib/live.ts:6-118`
- **Issue:** A new/renamed Postgres table silently stops reloading pages unless someone remembers to extend the map (the `*` escape hatch hides misses). It also encodes the same cross-cutting knowledge that the per-mutation invalidation lists and `queries.ts` keys hold.
- **Suggestion:** At least guard it with a test (every `keysByTable` key against the migration table list and the query keys used in `queries.ts`); ideally derive it in one place.

### [NOTE] Hand-rolled markdown reader in the chat/review rendering
- **File(s):** `web/src/lib/markdown.ts` (with `markdown.test.ts`)
- **Issue:** Deliberate and security-sound (model output is never taken as HTML, handles streaming partial text), but it is an in-house subset parser; spec-compliance gaps will be found over time by users pasting richer markdown (nested lists, headings-in-lists, autolinks, footnotes).
- **Suggestion:** Keep it — the decision is well-reasoned — but budget for growing the subset deliberately (and note that the backend's `internal/gfm` serves a different purpose, so there is no backend duplication).

## 3a. Frontend — look & feel (visual design, hierarchy, interaction polish)

This section is the "how does it look and feel" part of the review: what the app is like to be in,
where it feels considered, and concrete improvements. Verified by reading every page and the
shared components (the app wasn't run; the notes are about structure, tokens, typography,
density and interaction patterns, not pixel-perfect screenshots).

**What is genuinely good and should be protected:** a coherent design system (deep ink +
violet-blue primary + one colour per agent, Bricolage display face, consistent radii/columns);
every animation respects `prefers-reduced-motion` (fade-in, live-pulse, stage-sweep, map-pulse,
view transitions); empty states *teach* (they say what to do next and link on); the "New case"
dialog explains what happens next; dialogs for destructive actions say exactly what stays and
what goes; keyboard fluency is deep (j/k/o, a/r, contextual `<kbd>` hints); the dark "At work
now" band and live dots make the system feel alive; the relation map is an ambitious, careful
centerpiece; the run transcript reads like a real terminal with live-follow. None of the
criticism below is about the things above.

### [MEDIUM] The ink "band" colour is done two different ways — one of them breaks when dark mode turns on
- **File(s):** `web/src/routes/(app)/guild/capacity/+page.svelte:55-103` (`bg-foreground` + `text-white` + seven `text-[#c9c6e6]`), `web/src/lib/components/cases/LiveBand.svelte:36-38` (`bg-band text-foreground` with `class="dark"`), `web/src/lib/components/cases/StageMark.svelte:16-18` (`bg-foreground text-background`)
- **Issue:** Dark-mode variables are fully prepared in `layout.css:56-88` (`.dark` flips `--foreground` to a light colour). LiveBand and StageMark use the semantic inverse (`bg-band` with an adapt-to-context foreground, or `bg-foreground text-background`), so they survive a dark mode toggle. The capacity hero card instead hardcodes `bg-foreground` with `text-white`/`text-[#c9c6e6]` — the moment `.dark` is switched on, that card becomes a *light* panel with white text. Two ways to draw the same "ink band", one of which is a trap for the feature the roadmap explicitly has queued.
- **Suggestion:** Add a `--band-foreground`/`text-band` token (LiveBand's band is constant `#16133a` in both modes; its labels should derive from a token, not from `.dark` flipping the foreground). Switch the capacity hero to `bg-band` + `text-band-...` so the two bands can't diverge again.

### [MEDIUM] The diff — the review moment of the product — is plain text with no syntax colour and no comments on lines
- **File(s):** `web/src/lib/components/runs/DiffView.svelte:63-128` (every line rendered as text: `whitespace-pre` rows, `+`/`−` tints), `web/src/lib/reviews.ts` (`fileMarks`)
- **Issue:** The "Ack and push" decision is the moment an engineer actually reads code, and it is a monochrome `+`/`−` table; QA's comments are shown as cards that say "line 7" instead of being at line 7. This is the roadmap's own open item ("A decision worth looking at: the diff with syntax colours and QA's comments on its lines") and it is the single highest-leverage visual upgrade in the app.
- **Suggestion:** Tokenize the diff lines for language-aware colour (a lightweight highlight that only tints strings/comments/keywords, or a worker-based highlighter so the UI never blocks), and anchor QA's comments as pins on the right edge of their file+line; clicking a pin scrolls to and highlights the line, clicking a comment in the list scrolls to its pin. Start with comments-on-lines (pure markup, no highlighter), then syntax colour.

### [MEDIUM] Arbitrary pixel sizes everywhere defeat the type scale (the roadmap's "type scale without a hole" is only partly done)
- **File(s):** across pages — e.g. `text-[13px]`, `text-[15px]`, `text-[11px] leading-[14px] tracking-[0.06em]`, `text-[12.5px]`, `text-base`, `text-lg` mingle freely; headers are `text-[1.75rem]` (PageHeader), `text-[clamp(1.5rem,1.05rem+1.5vw,2.125rem)]` (band), `text-xl` (fill-window pages), `text-6xl` (capacity hero)
- **Issue:** The same kind of text (a table row, a helper line, a section title) is set at slightly different sizes on different pages (`text-[13px]` vs `text-sm`, `text-[15px]` vs `text-base`, 12.5 px in the transcript vs 13 px elsewhere), so hierarchy reads differently page to page and a global type change means touching a hundred arbitrary values.
- **Suggestion:** Collapse onto a named scale: a few semantic text utilities (e.g. `ui-text-caption / ui-text-body / ui-text-lede / ui-text-section` mapped to T-shirt sizes) or tailwind's default scale + one convention ("body = text-sm everywhere, captions = text-xs, lede = 15 px"). The arbitrary values are mostly deliberate (UI atoms clash), but the *repetition of the same chosen values under different spellings* is the drift.

### [MEDIUM] "Everything is a box": nested borders stack three levels deep
- **File(s):** `web/src/routes/(app)/guild/capacity/+page.svelte:105-184` (card > card > bordered list), `web/src/routes/(app)/knowledge/jira/+page.svelte:184-241` (Card > `divide-y rounded-lg border` list), `web/src/routes/(app)/settings/sources/+page.svelte:110-193`, `web/src/routes/(app)/tokens/+page.svelte:164-210`
- **Issue:** The roadmap critique "everything is a box … one level of surface, lines and space instead of borders" still largely holds: a bordered Card contains a bordered list whose rows are divided by lines — three painted edges around one list. It visually doubles the perceived weight of secondary content (the issues list inside the Jira card, the repos table card, the calls cards on capacity).
- **Suggestion:** Pick one surface per screen: give the card the border, draw its inside rows as plain `hover:bg-muted` rows with `divide-y` only, drop the inner `rounded-lg border` wrapper (in Jira, tokens, sources). Apply the same "one level" rule to the split-view lists, which already do this well.

### [MEDIUM] The same "kind → human label" map and the severity maps are re-declared per page (look & feel angle)
- **File(s):** `web/src/routes/(app)/knowledge/repos/+page.svelte:84-91` and `web/src/routes/(app)/knowledge/repos/[id]/+page.svelte:115-122` (`kindNames`/`kinds` — identical values, two copies); severity tone/dot maps in `work/+page.svelte:464-473`, `knowledge/findings/+page.svelte:106-115`, `repos/[id]/+page.svelte:45-49` (plus the ones listed in section 3)
- **Issue:** Beyond the code-drift argument, these duplicated maps make the UI itself inconsistent when someone changes one: the finding dots on the repo page (`bg-warning` for medium) already differ from Work's (`bg-attention/60`) and the findings page's (`bg-attention/60`). Same object, three slightly different colours depending on where you look.
- **Suggestion:** One `present.ts`-style module (severity tone/dot/label, kind labels, state tone) as in section 3 — but note the *visual* payoff: finding severity renders identically everywhere.

### [LOW] Exact time on hover is half-done (the roadmap's "71 places, none has it" is now ~half)
- **File(s):** `work/+page.svelte:512` and `knowledge/findings/+page.svelte:260-267` and ConfirmQueue set `title={formatDateTime(...)}`; but `guild/capacity/+page.svelte` time cells, the chat list's `shortAge` (`chat/+page.svelte:325`), LiveBand's `timeAgo` text, and the Jira list's `when()` have no `title`
- **Issue:** On about half the relative-time cells you get the exact moment on hover, on half you don't — so the behaviour feels arbitrary right where it matters most (waiting times in Work, sync freshness).
- **Suggestion:** A single `<Ago>`-style component (there is already an `Ago.svelte` for one style) that always sets `datetime` + `title`, and sweep the `shortAge`/`timeAgo` call sites onto it.

### [LOW] The run/case "start again"/"stop" moments and acking have no exit animation — decisions vanish abruptly
- **File(s):** `web/src/routes/(app)/work/+page.svelte:265-269` (a departing decision is replaced with no transition), `web/src/lib/components/cases/LiveBand.svelte` (a finished run just disappears)
- **Issue:** The roadmap's open item "Movement where an action changes something" is genuinely open: after an ack, the row leaves and the next opens with no sense of change (only the `fade-in` of the *new* selection), and a run leaving the live band just pops. With `prefers-reduced-motion` respected it's cheap to do well.
- **Suggestion:** A 120 ms exit (height/collapse or fade) on the item you acted on, gated behind `motion-reduce`; the view-transition infrastructure in `layout.css:191-201` is already there to build on.

### [LOW] No ⌘K / command palette for a tool people live in all day
- **File(s):** `TopNav.svelte` has only the four links + avatar; no global search is wired
- **Issue:** The roadmap has "⌘K to jump to pages, repositories, cases and runs" open, and it's the single biggest power-user nicety the app is missing — every other surface (repos, cases, runs) is reachable only by navigating, and the repo/case pickers live inside specific pages.
- **Suggestion:** A global ⌘K overlay backed by the existing `/api/repos`, `/api/cases` and `/api/runs` queries (or the `/api/repos/search` semantic search) that navigates with `resolve(...)`; reuse the case/repo picker components' data.

### [LOW] Dark mode is prepared but unreachable — the effort is currently dead weight
- **File(s):** `web/src/routes/layout.css:56-88` (full `.dark` palette), no toggle and no `prefers-color-scheme` wiring anywhere
- **Issue:** A complete, tuned dark palette sits deployed-but-invisible; reviewers can't verify it and it slowly rots (the capacity card above shows it's drift-prone). Either ship the toggle (top-bar icon, persisted, `prefers-color-scheme` default) or delete the palette until it's built.
- **Suggestion:** If dark mode is a roadmap goal, ship the toggle in the same change that fixes the `bg-foreground`/`text-white` tokens; it turns the whole feature on at once.

### [LOW] Keyboard hints and reality still differ slightly (complements section 3's A/R finding)
- **File(s):** `work/+page.svelte:628-639` (J/K/A/R/O hints), `knowledge/findings/+page.svelte:90-104` and `ConfirmQueue.svelte:115-125` (j/k works, but no `o` to open the finding's case/memory, unlike Work)
- **Issue:** On Work, `o` opens the case from the queue; on Findings and To-confirm the same muscle memory does nothing (the pages have no `o` binding). Small, but it's exactly the "same thing done differently in sibling screens" the roadmap complains about.
- **Suggestion:** Add `o` on Findings (open the finding's case if it has one, else the record page) and To-confirm; keep the hint rows accurate.

### [LOW] Obscure-but-real feel nits
- **File(s):** `web/src/routes/(app)/knowledge/repos/[id]/+page.svelte:362-378` (open-findings card shows only title + dot — no severity word, no file:line, and the row isn't clickable to the finding); `web/src/lib/components/runs/Transcript.svelte` (per-role colours are a second, non-token rainbow — sky/violet/amber/emerald — telegraphed nowhere; a legend line above the transcript helps new readers); `web/src/routes/(app)/guild/capacity/+page.svelte:40-41` (`endpointName` returns "Chat" for every non-embeddings row — the "Fact extraction"/"Chat" split reads oddly until you know Mem0 is the only service caller)
- **Suggestion:** Make the repo page's open-findings rows open `FindingDetail` in place (or link to `…/findings?id=…`), add a tiny transcript legend ("zunft › notes · model › messages · zunft · tool calls"), and label the capacity endpoint column "Endpoint" with the actual endpoint rather than collapsing non-chat to a human word.

**Suggested "nice-to-have" upgrades, in rough priority (all low-risk, none required):**
1. Diff syntax colours + QA comment pins and click-to-scroll (MEDIUM above — the flagship).
2. ⌘K palette (LOW above).
3. Dark-mode toggle **with** the token fix, else delete the palette (LOW above).
4. A 1-2-3 onboarding strip on the empty Work/Knowledge screens for a *brand-new* Zunft ("Connect a git server → wait for summaries → let the Auditor run") — the current empty states explain, but not in sequence.
5. A "What does my ack do?" hover on the ack button (the block already lists what happens; currently it's prose in the detail pane).
6. Notification-style break on the "At work now" band when a run ends badly (a brief destructive flash on the band, not a toast) — failed runs otherwise surface only in Work's Stuck tab.

---

## 4. Backend — plumbing (`llm`, `runner`, `sandbox`, `gitproxy`, `repocache`, `sources`, `githubapp`, `pulls`, `jira`, `outbox`, `changeset`, `memory`, `egress`, `chat`, `mcpserver`, `coderead`, `web`, `secretbox`, `modeljson`, `relations`, `codeprint`, `fetch`, `catalog`)

### [MEDIUM] `relations.compute()` rebuilds the entire repository graph on every read — O(repos × modules × repos)
- **File(s):** `internal/relations/relations.go:229` (compute), called from `Graph` (102), `ForRepo` (117), `Briefing` (147), `Neighbours` (661); the nested module matching loop at `:402-413`
- **Issue:** Every page load and every run briefing re-runs ~8 queries and re-derives every link, including nested module-prefix matching. The inputs change only when the Indexer records connections or an engineer edits links — nothing invalidates, so the cost is paid on hot paths (API graph page, per-run briefings) and scales quadratically with repo count.
- **Suggestion:** Cache the `world` and invalidate on the few write paths (`Add`, `Hide`, `NotOurs`, `Remove`) or memo on a cheap "relations changed since" marker (max `updated_at` across the relevant tables); build module/project maps once per compute, not inside the loops.

### [MEDIUM] `codeprint.Store.Overlap` holds a package-wide mutex across DB round-trips and the whole text scan
- **File(s):** `internal/codeprint/codeprint.go:201-230`
- **Issue:** `Overlap` holds `s.mu` for the entire function: the >30 s fingerprint refresh (with per-repo DB calls) *and* the full shingle matching over every repository. This runs on the server path for every web-tool request (`search_web`, `fetch_page` from runs and chat), so concurrent egress checks serialize on the lock and on DB latency.
- **Suggestion:** Refresh fingerprints into an immutable snapshot under the lock (or with a fine-grained lock), release, then match against the snapshot.

### [MEDIUM] LLM gate lease/expiry/polling constants are scattered magic numbers whose only link is prose
- **File(s):** `internal/llm/shared_gate.go:21,97-100,262-281,284-310,330-335`; `internal/db/queries/llm.sql:58,80`; `internal/llm/proxy.go:383`
- **Issue:** The gate's shared-state contract is a web of disconnected constants: the DB slot expiry (`interval '1 minute'` in SQL), `maxHold = time.Hour`, the releaser's `10*time.Second` budget, the 1 s tick with grant every 5 ticks, the 5 s listener reconnect. Changing the DB lease silently unmatches the Go side (`release`'s 10 s budget and `maxHold` both assume a 1-minute lease). There is no single place stating "slot lease = 1 min, must be > release timeout".
- **Suggestion:** Named constants with the invariant enforced (a unit test that `releaseBudget < slotLease`), and pass the lease interval as a parameter to `ExpireLLMSlots`/`GetLLMGate` instead of hardcoding `interval '1 minute'` in SQL.

### [LOW] The text-truncation helper family spans the whole backend (~20 sites, >10 names) — same concept, subtly different semantics
- **File(s):** `short`/`cut8`: `changeset/changeset.go:198`, `runner/runner.go:316,425`, `outbox/outbox.go:1309`, `audit/audit.go:137`, `briefing/briefing.go:340`, `indexer/summaries.go:859`, `chat/tools.go:179,703`, `pulls/comments.go:332`, `qa/splits.go:521`; `clip`: `jira/client.go:303`, `pulls/checks.go:244`, `chat/chat.go:381`, `outbox/outbox.go:1321`, `cases/timeline.go:236`, `web/search.go:221`; `tail`: `runner/runner.go:631`, `sandbox/sandbox.go:97`; `hint`/`notFound`: `sources/sources.go:176,785` vs `jira/jira.go:102,595` (byte-identical today); `quote`-ish: `outbox/outbox.go:1316`, `chat/tools.go:171`
- **Issue:** Some `clip`s are rune-safe, some byte-safe with UTF-8 correction, some plain index cuts; `short` returns 8 chars in some packages, 7–10 in others; `tail` 4000 hard-coded vs parameterised. A behaviour fix (say, always appending "…") silently misses most copies. (Same disease as the truncation finding in section 2 — this is the cross-repo breadth of it.)
- **Suggestion:** One small package (e.g. `internal/xtext`) with `Clip`, `Short`, `Tail`, `Hint`; map the call sites onto it. At minimum, unify `hint`/`notFound` between sources and jira, which are identical today.

### [LOW] Hardcoded `"main"` as the default-branch fallback in source sync
- **File(s):** `internal/sources/sources.go:586-589`
- **Issue:** `if branch == "" { branch = "main" }` guesses every git server's default branch. When the listing omits `default_branch` (e.g. a new GitLab project) and the real default is `master`/`trunk`, Zunft pins `refs/heads/main` and every later sync fails, with no knob to correct it.
- **Suggestion:** Resolve the default lazily (store empty and let `repocache.Sync`/the update path read the remote's `HEAD` via `git ls-remote --symref`) instead of assuming a name.

### [LOW] The fake model is coupled by substring to Mem0's "Memory Extractor" system prompt
- **File(s):** `internal/llm/fake.go:273`
- **Issue:** `strings.Contains(system, "Memory Extractor")` makes the scripted fake recognise Mem0's extraction by the pinned `mem0ai` library's prompt wording. If that wording changes on an upgrade, the fake silently returns `{}` and dev/CI memory extraction produces zero facts with no error.
- **Suggestion:** Zunft controls `mem0/app.py` — pass an explicit marker the fake keys on instead of the upstream prompt text.

### [LOW] Two hand-rolled HMAC token derivations from `ZUNFT_SECRET_KEY`; a third pattern for the webhook secret
- **File(s):** `internal/llm/proxy.go:81-88` (`WorkerToken`, HMAC "zunft worker model calls") and `internal/coderead/remote.go:29-36` (`Token`, HMAC "zunft code reads")
- **Issue:** The same "derive a service token from the shared secret with a purpose string" pattern in two places with magic purpose strings; nothing forces consistency, and any future internal token (git-proxy, fetch) would be a third copy.
- **Suggestion:** One `secretbox.Derive(secretKey, purpose)` used by both; purpose strings as named constants.

### [LOW] GitLab's `oauth2` username convention leaks into the generic per-repo credential path
- **File(s):** `internal/sources/sources.go:761-765,780-782`
- **Issue:** Repos with a source get the right username per server kind (`x-access-token` vs `oauth2`), but a hand-added repository always uses username `oauth2`, whatever server it lives on. It works on GitHub only because GitHub ignores the username — a silent coupling to a GitLab convention that surprises the first non-GitLab server added by hand.
- **Suggestion:** Carry/derive the server kind per repo (or document why `oauth2` is universally safe); make the choice where the token is stored, not hidden in the lookup.

## 5. Docs (`docs/`, `README.md`, `ROADMAP.md`)

The docs are in excellent shape: the intro → quickstart → tour ramp is coherent, concepts define terms before heavy use, every env var in `internal/config` is documented (and no undocumented ones exist), the MCP tool list matches `internal/mcpserver`, the Makefile targets and role prompts are current, and the decisions page is exceptionally well-reasoned. What remains is stale leftovers from the two recent removals (module proxy, consults) and a few misleading specifics:

### [MEDIUM] Docs still describe the removed module proxy / "Go version check" as current outbound paths
- **File(s):** `docs/src/content/docs/concepts/egress.md:20`; `docs/src/content/docs/project/egress-review.md:16,56`; `docs/src/content/docs/project/architecture.md:55`; `docs/src/content/docs/guides/deploy.md:140`; `docs/src/content/docs/project/design.md:205`; also stale code comments `cmd/zunft/main.go:110` and `internal/config/config.go:24`
- **Issue:** D65 (module proxy) is marked "Superseded by D99" on the decisions page and ROADMAP 4e says D99 "Replaces the module proxy", yet these pages still say the worker runs "the git **and module** proxies" (architecture.md:55, deploy.md:140), and egress.md:20 / egress-review.md:16 still list an outbound channel "**Go version check** … to proxy.golang.org" with its bypass row (egress-review.md:56). There is no module-proxy code (`grep proxy.golang|GOPROXY` → nothing; only `internal/gitproxy` exists).
- **Suggestion:** Drop "and module" in architecture.md:55 and deploy.md:140; delete the "Go version check" rows in egress.md/egress-review.md and the bypass row; reword design.md:205 to point at the D99 fetch sandboxes; fix the two code comments in the same change.

### [MEDIUM] architecture.md references a `zunft-system` namespace that never exists
- **File(s):** `docs/src/content/docs/project/architecture.md:22` (runtime diagram), `:360` (security-mechanics bullet)
- **Issue:** Everything else uses the install namespace (`helm … -n zunft`; runs-in-kubernetes.md:6 "e.g. `zunft`"; `deploy/kind/check-runs.sh` with `ZUNFT_NAMESPACE=zunft`). `zunft-system` appears nowhere else in the repo. A new adopter will look for the wrong namespace.
- **Suggestion:** Say "Zunft's namespace (e.g. `zunft`)" in both places.

### [MEDIUM] decisions.md marks D67 "Proposed" though it is fully implemented
- **File(s):** `docs/src/content/docs/project/decisions.md:80` (D67)
- **Issue:** The only "Proposed" row on the page, yet everything D67 decides is built and documented as current elsewhere (run-token hash, sandbox settings, no file-editing tools for read-only roles, single submit with up to two reminders, token budget + time limit, Docker sandbox / process opt-in). The page's own rule says "Proposed means it hasn't been confirmed yet".
- **Suggestion:** Mark D67 "Decided".

### [LOW] The consults removal is invisible on the decisions page
- **File(s):** `docs/src/content/docs/project/decisions.md` (D22, D23, D50, D73 all "Decided", with "Why" cells describing the consult flow; D3/D7/D21/D25 mention consults as current)
- **Issue:** Commit 349fefb removed the consults feature entirely (nothing drafts one any more); ROADMAP notes it under Ideas and the docs pages were scrubbed, but the decisions page — AGENTS.md's ground truth — still presents consults as live and gives no sign they are gone.
- **Suggestion:** A status note on D73 in the style of the page's "Superseded by…" entries ("Removed 2026-12-18: nothing had ever drafted a consult; the shared egress checks still cover the web tools; D73–D75 stay on record"), with pointers from D22/D23/D50.

### [LOW] index.mdx advertises "questions for outside models" as a shipped capability
- **File(s):** `docs/src/content/docs/index.mdx` (~line 186, the "Checks on everything outbound" card)
- **Issue:** "Web searches and **questions for outside models** pass gitleaks, internal names, your own code, Presidio and a judge on your model" — "questions for outside models" is the removed consults feature; today only the agents' web tools (`search_web`, `search_code`, `fetch_page`) run the checks.
- **Suggestion:** Reword to "Web searches and page fetches for agents pass …".

### [LOW] configuration.md lists the OCR env vars without saying they are run-side
- **File(s):** `docs/src/content/docs/reference/configuration.md:108-110` (`ZUNFT_RUN_OCR`, `ZUNFT_RUN_OCR_RULE`, `ZUNFT_RUN_OCR_BACKGROUND`)
- **Issue:** These are not parsed by `internal/config`; the runner reads them with `os.Getenv` inside the sandbox (`internal/runner/ocr.go`, `runner.go:45`), and the defaults are baked into the runner image. Placed among the server/worker settings, a deployer may set them where nothing reads them.
- **Suggestion:** A one-line note: "Read by `zunft run` in the run environment (the OCR pass), not by the server; the defaults ship in the runner image."

### [LOW] decisions.md "Why" cells that only cite the original question IDs (O1–O20) are opaque
- **File(s):** `docs/src/content/docs/project/decisions.md` (e.g. D18 "(O5)", D21 "(O9, O12)", D26 "(O15)", D37 "(O1)", D92, D99)
- **Issue:** The page says "the question's ID is in brackets", but the questions are never defined anywhere on the page — D18's whole reason for Go + Postgres is "(O5)". Unexplained for a new adopter.
- **Suggestion:** Expand each bare (O#) into the one-line question it answered, or add a short "The original questions" appendix.

### [LOW] `search_code` is two different tools under the same name
- **File(s):** `docs/src/content/docs/reference/mcp-tools.md` (people table line 24, runs table line 38); `docs/src/content/docs/guides/laptop.md:133`
- **Issue:** For people/chats it searches the team's repositories (from the worker's clones); for runs it searches public code on Sourcegraph. Both tables are correct, but the identical name with contradictory meanings ("not the team's code") is a real confusion source.
- **Suggestion:** A one-line disambiguation on the people table too, or rename the run-side tool.

### [LOW] architecture.md's runtime diagram draws planned sources as live
- **File(s):** `docs/src/content/docs/project/architecture.md` (diagram lines 26–40: worker arrows to "Jira, GitHub, Mimir, Loki, Kubernetes API" and "Alertmanager ──► zunft server")
- **Issue:** The caption says these are planned, but the diagram shows them as ordinary arrows; ROADMAP 8b (observability ingestion) is open.
- **Suggestion:** Mark the planned arrows (dashed or "(planned)") so the diagram matches design.md's status column.

## 6. Summary

**Overall verdict:** a genuinely well-architected, carefully documented codebase — Go backend, SvelteKit SPA, docs — with unusually disciplined design docs (D-numbers), one-place-per-concern kind tables, real concurrency care (Postgres leases/advisory locks, `--force-with-lease`, dead-replica expiry), thorough fakes for every external system, and exceptional "why" comments. None of the findings are correctness bugs in the current code; they are seams that will break or drift silently under the next change.

**Counts:** 7 high · 34 medium · 33 low · 1 note = 75 findings (some group several concrete sites). Section 3a (look & feel) additionally ends with a "nice-to-have" upgrade list.

**What to fix first** (highest leverage):

1. **The five duplication-with-drift clusters** (backend): slot-starting sweeps, evidence recorders (3 file-size caps today), run-start auditing, ticket creation, and a single truncation helper. Each is already divergent; a new agent/role or evidence field multiplies them.
2. **The layering tears:** `runs → jira`, `compactor → audit`, `cases → agents`. All three are one-line, low-risk extractions back to the shared core (hook, shared text helper, local deps struct).
3. **The relation-ordering-by-English-string and `"auditor:"`-prefix coupling** — machine semantics living in user-facing prose/literals, silent when they break.
4. **Frontend:** the Work monolith (extract a `QueueTable` + per-tab components), the unprojected/unconditionally-polled case payload, and the drifted convenience maps (severity/state/verdict, role list, invalidation lists). The `&& true` guards are trivial, do them now. **Look & feel first:** anchor QA's comments on diff lines + syntax-colour the diff (the review moment — the roadmap's own flagship item), then the dark-mode token trap (capacity card breaks when the prepared `.dark` palette is switched on), then ⌘K and exact-time-on-hover; the rest of §3a is cheap polish.
5. **Docs cleanup:** the module-proxy/"Go version check" leftovers (egress page is a *security* page listing a channel that no longer exists), `zunft-system`, D67 status, and the consults-not-recorded-on-decisions gap. Plus the repo's own `AGENTS.md` still naming consults.

**A note on method:** findings were gathered by parallel deep-reads of the backend core, agent and plumbing packages, the frontend, and the docs, cross-checked with my own reads. Claims I re-verified myself before writing them down include the `&& true` keyboard guards, `role="tablist"` without arrow keys, the `main`-branch fallback in sources, the D67 status, the `zunft-system` references, tool-name drift (`suggest_case` in `internal/chat`, `get_case` in `mcpserver`), and `AGENTS.md`'s consults references (deleted with the feature on 2026-12-18). No test suite was run; where a finding asserted behavior, it was checked against the code rather than assumed.

## 7. Resolution (2026-12-19)

Every finding in this file was fixed in the same working tree. What was done, by area:

**Backend core (§1).** The Jira coupling in `internal/runs` became a `WithIssues` hook implemented in the wiring (`cmd/zunft/wiring.go`); the duplicate worker heartbeat was removed (one mechanism); relation ordering now uses a typed `RelationKindOf` rank instead of matching English sentences; `api.Services` was split from the extra HTTP handlers and `serve()` no longer mutates it; `worker.Deps` validates the agent services at start (and tolerates `RunBackend none`); run-ending was unified behind `endRun`/`endRunDone` (audit + follow-up in one transaction for `Finish`, `Cancel`, `Stop`, `ExpireOverdue`, plus a new `QueueTracked` that audits `run.start` in the one place a run is born); `rand.Read` errors are checked via a shared `randomBytes`; the `submit.go` empty-kinds guard; config parsing derives once and caches; `runs/web.go` split into `webbudget.go`/`weburls.go`/`docs.go` with a multi-row insert and an immutable docs list; the handover trim is rune-safe; API kind-dispatch was centralized.

**Backend agents (§2).** The slot-starting sweeps (Indexer/Auditor/Compactor) became one `internal/runslots.Fill` loop; the four evidence-recorder closures became shared `repocache.Lines`/`FindQuote` with one `MaxEvidenceFile` cap; `audit.Snippet` moved to `internal/quote` and the compactor→audit import is gone; `internal/cases` no longer imports the composition root; `"auditor:"` is now `findings.DetectorPrefix`/`Category` with named judgement-status constants and `SeverityRank`; evidence is unmarshaled into `findings.Evidence` everywhere; `briefCompaction` reuses `Findings.Kept`; run starts audit via `runs.QueueTracked`; ticket creation is one `engineer.MakeTicket`; `workItemFrom` no longer fetches the ticket's own PR twice; `BranchPrefix` and a named chain-walk constant replaced magic strings; truncation helpers consolidated into `internal/xtext` (`Short`/`Clip`/`ClipBytes`/`Tail`/`BriefingCap`); the sandbox layout is exported from `internal/sandbox` and used by the agents (incl. the slash-less prefix quirk the tests lock in); common briefing variables go through one `xtext.SetCommonBriefVars`.

**Backend plumbing (§4).** The repository graph is no longer rebuilt per read (cache invalidated on writes); `codeprint.Overlap` refreshes into a snapshot instead of holding a mutex across the scan; the LLM gate's lease/expiry/polling got named constants (with a `releaseBudget < slotLease` test); source sync no longer guesses `"main"` — the default branch resolves lazily from the clone's HEAD and is written back to the row (`repocache` + `worker`); the fake model keys on a Zunft-controlled marker added to `mem0/app.py`; the two HMAC derivations share `secretbox.Derive`; the truncation helpers across changeset/runner/outbox/chat/pulls/jira/cases/web/sandbox now use `internal/xtext`; two small API endpoints were added (`GET /api/dependency-requests/{id}`, `?repo=` on `/api/findings`) and the API schema + TS types were regenerated.

**Frontend (§3, §3a).** Dead `&& true` guards removed; the agent-role list is one source (`agents.ts` `isAgentRole`); the severity/state/verdict maps live in one `present.ts` and render identically everywhere (including the previously-divergent medium dot); the A/R hints only show for decisions that bind the keys and `o` was added to Findings; the Findings page keeps its tab and selection in the address; mutation invalidation goes through one `invalidate` helper; polling is gated (a closed case no longer refetches its detail forever); the repo page fetches one repo's findings server-side; the dependency-request page uses its new `{id}` endpoint; `Segmented` got arrow-key/Home/End support; the dead `counts.findings` getter is gone; `HintButton` no longer nests a tooltip provider; the LiveBand clambers its slot meter; the `wide()` breakpoint lives once; `ReviewSection`'s cast is gone; `live.ts` keysByTable is additionally guarded by a test against every query-key prefix the app creates; **Work's four queues were extracted into a shared `QueueTable`**; the empty-Work onboarding strip, a **⌘K command palette**, a **dark-mode toggle** (with the capacity card's band fixed to a stable `bg-band`), and **QA-comment pins in the diff** were added.

**Docs (§5) and AGENTS.md (§1a).** Module-proxy/"Go version check" leftovers removed from egress/decision/architecture/deploy/design pages and two code comments; `zunft-system` → "Zunft's namespace" (runtime diagram + security bullet, planned sources marked); D67 → Decided; the consults removal is recorded (D73) with a legend note; `index.mdx`, the OCR configuration rows, the `search_code` dual meaning, the tour's "Team memory" → "Memory", and the roadmap's done items were updated; AGENTS.md drops consults and names `refute_memory` under the runs' tools.

**Verification (all green):**
- `go build ./...`, `go vet ./cmd/... ./internal/...`, `gofmt` clean.
- `go test ./cmd/... ./internal/...` — full suite incl. integration tests (twice, after the last backend change).
- `npm run check` (svelte-check 0 errors), `npm run lint` (prettier + eslint), `npm test` (115 tests) in `web/`.
- `make web` (production SPA) and `make build` (single binary with the UI embedded).
- Docs site builds with all internal links valid.
- **E2E (`make e2e`, QA scenario) passed** against a fresh database with the model pointed at the remote `deepseek-v4-flash` (plusKI Intern), embeddings on local Ollama.
- **Later addition — OCR on by default:** `ZUNFT_REVIEW_OCR` defaults to `true` (config, Helm chart `reviewOcr`, docs). Full `go test` suite green with the new default, and the QA E2E rerun on the new default showed the Open Code Review pass running natively beside QA and the synthesis merging both voices into QA's review ("flagged by two reviews; kept once"), with QA's verdict standing.

**Deliberately left open (transparent, not forgotten):**
- A full typographic re-scale (the many arbitrary `text-[13px]`-style values) was **not** swept — it is a large, taste-dependent design change; the shared components now use one source for the important maps instead.
- The "everything is a box" nesting on some cards (Jira/tokens/sources) and the run/decision **exit animations** and the live-band failure flash remain as design directions from §3a's nice-to-have list; they are tracked there.
- The API `/api/cases` payload keeps its current shape (a server-side summary projection was scoped out; polling is gated instead).
- Nothing was committed: the working tree holds all changes (plus the untracked `REVIEW-FINDINGS.md`). `AGENTS.md` is gitignored in this repo, so its content fix lives in the working tree only — you may want to track it.
- The dev stack (`dev-api` on :8070, `dev-web` on :5175, and the Compose services) is left running so you can look at the UI; `make dev-stop` stops it.




