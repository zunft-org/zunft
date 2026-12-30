---
title: "What Zunft does on a pull request"
description: When Zunft starts a fix, pushes without an ack, and posts, edits or deletes a comment on a pull request — the whole matrix.
---

Everything Zunft does on a pull request, in one place: which run starts, which push goes without an ack and under which live conditions, and which comment is posted, edited or deleted — or nothing at all. [Architecture](architecture.md) is how it is built.

This applies only to **Zunft's own pull requests**: a pull request of a branch Zunft pushed for a task (`zunft/…`), carrying that task's change. A person's pull request answers its author here; Zunft only reviews it. A pull request a bot opened (D155) is noticed but not reviewed on its own: it waits in Work's *Needs you* queue until an engineer starts its review in Zunft.

## The three fix loops

Zunft manages the pull request of each of its own changes: it keeps it green and mergeable while the head is its own — a commit Zunft pushed, or one of the cooperating tools on GitHub that push to the branch too (artifactsync, a fork rebaser, …) — and it **yields the moment a person commits**: a failure on a head a person pushed is theirs to fix, and the branch is only worked on again when a person asks (a review, an input sent back).

A commit counts as Zunft's own when its author is the configured git identity, or a cooperating tool: a bot GitHub knows (author type Bot, or a login ending in `[bot]`), or a login, email or name the deployment lists (`ZUNFT_GITHUB_TOOL_LOGINS`). A person commits under anything else, and the automatic loops leave it.

| Loop | Trigger | Run | Where it starts |
|---|---|---|---|
| Failing checks | checks fail on the current head of the task's pull request, while the head is Zunft's own or a cooperating tool's | Engineer, reason `checks` | the failing commit, on the task's branch |
| A branch that can't merge | the head no longer merges into the default branch, while the head is Zunft's own or a cooperating tool's, no run on the task | Engineer, reason `conflict` | rebases the branch's commits onto the default branch, stops at the first conflict |
| Requested changes | a person (not a bot) submits `changes_requested` on the current head | Engineer, reason `review` | the reviewed head, briefed with the review body and its comments on the diff |

One run per failed commit, per conflicting head, per reviewed head. A queued or running Engineer run of the task delays the next; a person's pull request, a review of an older head, and a bot's review are ignored. A later `changes_requested` on the same reviewed head replaces the recorded text, not the run.

The change each loop makes is held to the same bar as any change: checked, reviewed by QA, acked. The differences are only in the push and the comment below.

## Pushes without an ack

Every push waits for an engineer's ack in Zunft — **except** a fix or a rebase of the few that are pushed without an ack, if every condition holds **at the moment of the push**, asked live from GitHub, not from what the webhooks said:

| Push of … | Conditions, besides the common ones | If a condition fails |
|---|---|---|
| a fix for failing checks | a check still fails on that commit on GitHub now | waits for an ack; the notice says why |
| a fix for requested changes | the reviewer's **latest** standing review still requests changes (a later approval or dismissal stops it) | waits for an ack |
| a rebase of the branch | every commit of the branch is Zunft's own or a cooperating tool's — a rebase replaces them | waits for an ack |

Common to all three: the pull request is open and is the task's own; GitHub's head is still the commit the change goes on top of (the push is `--force-with-lease` on exactly that commit, so it can never push over a head that moved); and fewer than **3** such pushes were made on the pull request — fixes and rebases together.

A person's approval on GitHub used to stand in for the ack of a fix; it decides nothing for the push any more. It is still recorded and shown on the task.

## The three notices

One comment per kind, posted when a fix or a rebase starts, then **edited in place** as things go — a new failure, a new conflict or a new review never adds one; edits aren't mailed, which is why the first post is a new comment:

| Notice | Posted when | Edited to | Deleted when |
|---|---|---|---|
| **Checks** (`check_notice_comment_id`) | a fix for failing checks starts | checks pass again; it fails again; the push waits, went, failed, was dropped, sent back, replaced or taken back | never — kept, and says the checks pass |
| **Merge conflict** (`conflict_notice_comment_id`) | a rebase starts | the conflict is cleared; the push waits, went, failed, … | never — kept, and says the branch merges again |
| **Requested changes** (`change_request_notice_comment_id`) | a fix for requested changes starts | a later review on the same head (who asks in the end); the push waits, went, … | a person's **approval of the current head** takes it away |

Every edit appends where things stand: whether a push of its kind waits for an ack and why (the checks pass again, someone pushed, the 3 pushes are used, or the branch carries commits that aren't Zunft's or a tool's), and the pushes of its kind Zunft made without an ack, each numbered ("push n of at most 3").

## What gets no push and no comment

| Situation | Result | Why |
|---|---|---|
| A person pushed to the branch after Zunft | checks-fix: **not started**, left to them; a fix or rebase already on its way: **push refused** (moved) or **taken back** if it waited | the failure is theirs; the push is lease-pinned to the exact head |
| A cooperating tool pushed to the branch | keeps managing: the checks-fix starts, a rebase can still go without an ack | a tool's commit counts as Zunft's own — a bot by GitHub's convention, a service account by the deployment's `ZUNFT_GITHUB_TOOL_LOGINS` |
| The 3 auto-pushes are used | the push waits for an ack | the cap keeps a loop from running unattended |
| Checks were run again and pass | the fix waits; a fix that hadn't finished is stopped | no need to push a fix for nothing |
| The reviewer asks, then dismisses or approves the old head | the fix waits for an ack | only an approval of the **current** head answers requested changes |
| A bot reviews | nothing | people's verdicts are the signal |
| The reviewed head moved on | no fix starts; the recorded request is left with a note | the review asked about commits that are no longer the pull request's |

## QA's review

- A reviewed head is proposed after the ack and **posted as a comment review** — the only review Zunft posts.
- When new commits arrive, the new review **rewrites the review's text in place**: a pull request carries one review of Zunft at a time.
- GitHub mails nothing for an edit, so a rewritten review with **comments or missing tests** gets one short comment that links to it; the comment for the commits before is deleted. A review with nothing to act on leaves none — good news needs no mail.
- A push during a review stops it only when the head is gone; a merged or closed pull request stops it too.

## Branches people send back

A person's input on a task re-opens the loop: the change goes back to the Engineer (reason `input`), and only **that** change is carried onto a branch someone else pushed (reason `moved`). A fix for checks, a fix for requested changes or a rebase is never replayed onto a moved branch — it stays in Zunft, where an engineer can still have it pushed.

## Reading the task instead of the pull request

The same facts live on the task in Zunft: the task shows its pull request with the checks, the conflicts, the approval, the pushes Zunft made without an ack, and the review Zunft posted. The waiting push and its reason are a decision in Work ("Ack the push", "A fix for the requested changes waits for your ack"). The notice on GitHub and the task never disagree for long: both are updated from the same outbox events.
