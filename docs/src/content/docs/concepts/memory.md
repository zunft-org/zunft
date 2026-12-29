---
title: Memory
description: Personal notes and team knowledge, confirmed by a second engineer and shared by agents and engineers' own tools.
---

Zunft's memory holds what the team has learned and hasn't written down yet: "billing-api's integration tests need the ledger stub running", "every user-visible change goes behind a feature flag". Agents use it in their briefings, and engineers' OpenCode reaches it over MCP, so people and agents start from the same knowledge.

## Scopes

Every entry has a scope, which decides who sees it and whether it needs review.

| Scope | Who sees it | Review | For example |
|---|---|---|---|
| `personal` | Only its owner, in their own tools | None: usable right away | "I run `make dev-services` before the integration tests" |
| `repo` | Everyone, and runs on that repository | A second engineer confirms it | "billing-api's integration tests need the ledger stub running" |
| `team` | Everyone, and all runs | A second engineer confirms it | "Every user-visible change goes behind a feature flag" |
| `global` | Everyone using this Zunft, and all runs | A second engineer confirms it | Conventions that hold across teams |

- **Agent runs never see personal entries.** Their output is shared with the team, so they work only from reviewed knowledge.
- **Proposals from laptops start as personal.** The owner can share one later: it becomes a proposal in the chosen scope and goes through review.
- **Nobody confirms their own entry.** Any other engineer can, in Work › To confirm.

## How an entry lives

```mermaid
flowchart TB
  propose(["Proposed from the UI, a laptop tool or an agent"])
  propose -- "personal" --> personal["Personal: usable at once"]
  propose -- "repo, team, global, by an agent or tool with evidence" --> auto["Auto-confirmed: recorded in Automation"]
  propose -- "repo, team, global" --> waiting["Waits in Work › To confirm"]
  personal -- "Share…" --> waiting
  waiting -- "a second engineer keeps it" --> confirmed["Confirmed: agents and tools use it"]
  waiting -- "rejected" --> rejected(["Rejected"])
  confirmed -- "used again within 90 days" --> renewed["Renewed automatically: recorded in Automation"]
  confirmed -- "not confirmed again within 180 days" --> expired(["Expired"])
```

- **Provenance is kept:** who or what proposed it, from which source (the UI, `MCP (opencode)`), and who confirmed it.
- **Shared entries expire** after `ZUNFT_MEMORY_EXPIRY` (180 days) unless someone confirms them again — or they are still in use: an entry that fell due but was used again within `ZUNFT_MEMORY_RENEWAL` (90 days) is renewed by the machine, not retired. Personal entries stay until their owner deletes them.
- **What you type into Zunft is stored as you wrote it.** Text from tools and agents goes through the model's extraction (a call through the model proxy), which may split it into several facts, rephrase them, or keep none. The original text stays next to the extracted facts, so a reviewer can check the extraction.
- **An observation with evidence is confirmed automatically.** An agent's or tool's fact that cites at least `ZUNFT_MEMORY_CORROBORATION` (2) distinct sources is confirmed by the machine; anything a person wrote, or an observation without enough evidence, is a decision and waits for an engineer. Every machine call is recorded in Memory › Automation with its evidence, and can be undone there.
- **New text is compared only with facts of the same scope,** so a team proposal is never dropped because of someone's private note.
- **Memory never leaves the organisation.** Facts agents propose are about the team's own code and knowledge, and go through an engineer's confirmation before another agent uses them.

## The automation feed

Memory › Automation (the Automation tab on the Memory page) is what the machine decided on its own, newest first: auto-confirms, renewals by use and retirements, each with its evidence and a way back. Undo sends an auto-confirm back to review or restores an auto-retired entry, and the undo stays on the row — the automation is auditable.

## Refusals

An agent that sees a confirmed memory it believes is wrong can dispute it with `refute_memory` (its id from `search_memory`, why it's wrong, and the fact that should replace it when it can say one). A refusal is a claim, not a change: **the disputed entry keeps serving agents until an engineer decides** in Work › To confirm.

- **Ack** the refusal: with a correction, the entry's text is replaced and stays confirmed; without one, the entry is retired (removed from the engine and the table). Nothing makes it past the engineer.
- **Reject** it with a reason: the entry stays, exactly as it was.
- **One open refusal per entry** — a second dispute of the same memory is told that the first already waits in To confirm.
- **At most 3 ack items per run:** a run may keep 3 of its proposals and refusals waiting for a decision at a time, so the confirmation queue stays readable for an engineer.

## From your tools

Engineers connect OpenCode with a personal token ([Connect your laptop](../guides/laptop.md)). The memory tools:

| Tool | What it does |
|---|---|
| `search_memory` | Searches your personal entries and the team's confirmed ones, by meaning: "how do I run billing's tests" finds the ledger stub entry. A query that matches nothing returns no results, with the note to try different terms (D132) |
| `propose_memory` | Remembers a fact: personal by default, or proposed as `repo`, `team` or `global`. A run names the evidence it rests on (files, commits, links) in `sources`; an observation with at least `ZUNFT_MEMORY_CORROBORATION` distinct sources is confirmed on its own |
| `get_memory` | One entry with where it came from and who reviewed it |

Zunft tells the tool when to use them: search before starting a task, propose a fact when it learns something worth keeping, never store secrets or personal data. The other tools are in [MCP tools](../reference/mcp-tools.md).

## The engine

Memory is Zunft's own table in Postgres: one fact per row, with its embedding (pgvector) and a full-text index over the fact and its original text. It is part of Zunft's schema, migrated and backed up with everything else; there is no separate service. The worker's sweep runs the expiry and renewal ([Agent runs](runs.md)); it needs no model.

- **Adding:** text from tools and agents goes through the model's extraction through the model proxy; what you type into the UI is stored as written. Each fact is embedded with the configured embedding model (`ZUNFT_LLM_EMBEDDING_MODEL`) — its vectors must match the schema's column, whose size is set by `ZUNFT_LLM_EMBEDDING_DIMS` (default 1024) — and a fact within a small distance of an existing one of the same scope is dropped as a duplicate.
- **Searching:** hits are ranked by a blend of meaning and words (`0.7` times the cosine distance of the embeddings, `0.3` times full-text rank) and dropped below the relevance gate (`ZUNFT_MEMORY_MIN_SCORE`, D132), so a query that matches nothing doesn't suggest unrelated facts.
- **Renewal and expiry run in one sweep:** an entry that fell due but was used again within `ZUNFT_MEMORY_RENEWAL` is renewed; one that hasn't is retired. Both are the machine's call, marked and recorded in Automation, where a person can undo them.

<details>
<summary>Why Postgres and not a separate memory service or a knowledge graph</summary>

| | Postgres + pgvector | A memory service (e.g. Mem0) | Graphiti |
|---|---|---|---|
| **What it is** | One fact per row, with an embedding and a full-text index | A library that turns text into facts, stored in a vector store | A knowledge graph with facts that change over time |
| **Strengths** | One engine in Zunft's stack, same schema and migrations; review, scopes, provenance and the queue are just columns and queries | Turns conversations into facts automatically; ready-made API | Answers questions about relationships |
| **Costs** | Extraction and deduplication are Zunft's job (two calls through the model proxy per write) | A separate service in a Go stack; a model call on every write; its facts live outside Zunft's schema | A graph database to run; a model call on every write |

Extraction through the model proxy keeps the service in one language and records every call like any other. Graphiti is worth revisiting if questions about relationships between memories become the limit. The 4B laptop model sometimes keeps only one of several facts, or words facts as "User's …": check extraction quality on your own content with your model before rolling it out.

</details>

## Other kinds of knowledge

Learned memory is one of four kinds of knowledge Zunft works with:

| Kind | Examples | Where it lives |
|---|---|---|
| **Curated** | Guidelines, ADRs, runbooks | In git: `AGENTS.md` in each repository. Changed by pull request |
| **Learned** | The entries above | Postgres: Zunft's `memory_entries`, with review and automation |
| **Episodic** | Runs, reviews, cases and their timelines | Zunft's own tables, kept as records |
| **Derived** | Repository summaries, the catalog, the map | [What Zunft knows](knowledge.md), regenerated from the sources |

A learned entry that stays true over time belongs in the curated guidelines, through a pull request.
