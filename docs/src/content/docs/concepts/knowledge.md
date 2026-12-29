---
title: What Zunft knows
description: Repository summaries, the map of how repositories relate, the service catalog, findings, and the briefings agents start from.
---

A model with a context window of about 120k tokens can't read a team's raw repositories, tickets and catalogs at the start of every task. Zunft does that reading ahead of time and keeps a compact, current picture: what each repository is, how they connect, what's wrong, and what the team has decided. Agents get it in their **briefing**; engineers see it under **Knowledge**, and their laptop tools reach it over MCP.

Everything here is **derived state**: regenerated from the sources and never edited by hand, except where engineers correct or confirm it.

## Sources

| Source | What Zunft takes | How |
|---|---|---|
| **GitHub organisations, GitLab groups** | Repositories, kept in step | GitHub: the [GitHub App](../guides/sources.md#the-github-app) where it's installed, else a read-only token; GitLab: a read-only token. Listed every 15 minutes, fetched every 10 |
| **Repositories added by hand** | One repository | Its remote, with or without a token |
| **GitHub pull requests** (with the GitHub App) | Pull requests, reviews, CI results | Signed webhooks |
| **Engineers** | Memory, corrections to the catalog and the map | The UI and their laptop tools |

How to connect each: [Connect repositories](../guides/sources.md). Metrics, logs, alerts and Kubernetes are designed as sources but not built yet ([the full design](../project/design.md#planned-sources)).

**The repository cache.** The worker keeps a bare clone of each repository and fetches it every 10 minutes (`ZUNFT_REPO_SYNC_INTERVAL`), or when someone presses Sync. When the default branch moved, it stores the guideline files (`AGENTS.md`, `CONTRIBUTING.md`, `README.md`) for briefings. Runs never touch the cache; they clone through the [git proxy](runs.md#the-read-only-git-proxy).

## Repository summaries

For every repository, the [Indexer](agents.md#indexer) writes a structured summary of the default branch: purpose, kind, languages, how to build, test and run it, structure, what it offers and uses, deployment, conventions, owners and notes. Each summary is stored with the commit it describes and replaced when the branch moves.

Summaries go into every run's briefing, into `get_briefing`, and into the tools `search_repos` (full-text search over the summaries) and `get_repo_summary`. Knowledge › Repositories searches them too: a card per repository with its purpose, the services it runs as, its open findings and its summary's state, and filters for *needs attention* (a high-severity finding, a failed summary or a failed fetch).

## How repositories relate

Knowledge opens on the **map**: every repository of every git server, grouped by server and group, with the links between them. A link is one of three kinds: one repository **calls** another, **uses it as a library**, or **deploys** what the other builds.

| Kind | Found from |
|---|---|
| any | The Indexer's connections, each with the file, line and a quote that Zunft found in the file |
| deploys | The catalog: a service's workload or chart is in one repository, its code in another |
| calls | The catalog's dependencies between services, and cluster addresses in what a summary says the repository uses |
| library | `go.mod` requirements; Python packages declared and required in `pyproject.toml`, `setup.cfg`, `setup.py` and requirements files |
| any | Engineers, on a repository's page |

The Indexer reads connections the way a person would: a deployment tool's source, a template's remote base, an image path, a CI variable, a package requirement, an address in configuration. Zunft has no parser for these formats; it only checks that the quote is in the file at the summarised commit. A reference the Indexer can't match to a known repository or service is kept as *not matched*, and read again once the catalog gains a repository or service.

On the map, the layout flows left to right: what deploys or uses something stands to its left. Unconfirmed links are dotted. Pointing at a repository lights up its links; clicking one opens it beside the map with its neighbours around it. The **matrix** view (`?view=matrix`) shows the same links as squares, for when the map gets dense.

A repository's page also lists what holds for its [dependency requests](runs.md#dependencies-on-request) without asking anyone, and takes it back. It has **Around this repository**: what calls, uses or deploys it, what it calls, uses or deploys, and how each link was found, with the line as it reads. There engineers confirm or reject unconfirmed links, hide wrong ones and add their own, and link or dismiss the references the Indexer couldn't match. Loose names are never matched automatically: a wrong neighbour misleads more than a missing one.

The map decides what agents read beyond their own repository: QA, the Engineer, the Architect and the Compactor get their repository's direct neighbours, checked out next to it. The Auditor gets their purpose and summaries.

## The service catalog

The catalog lists the team's services, and for each one how it shows up elsewhere: the repositories with its code, the one that deploys it, its Kubernetes workloads, images, charts, owners, the services it calls and its alert rules. It's the key that tells Zunft that an image, a workload and a repository are the same thing.

The Indexer reports each repository's services with the files that show them; Zunft drops a service none of whose files exists. Where one repository deploys an image another repository builds, the service gets both. Engineers can reject a fact (it stays rejected when the next summary reports it again) and add facts by hand. Knowledge › Repositories has a Services view with filters for guesses, services without a workload and without an owner. `get_service` returns one service's entry, for agents and laptops.

## Findings

A finding is a problem the [Auditor](agents.md#auditor) reported in a repository: a category, a severity, an explanation, a fix, and the file and line as evidence, checked by Zunft. Findings in one file and category become one.

| Status | Means |
|---|---|
| `new` | Reported, nobody has seen to it. Shown in Work › New findings |
| `acknowledged` | Someone opened a case for it, or set it aside with *Not now* and a note. It stays open until the Auditor no longer sees it, and isn't picked for an automatic fix |
| `resolved` | The Auditor saw it fixed, its file is gone, or its case's check found it gone |
| `dismissed` | An engineer dismissed it with a reason, or accepted the Compactor's proposal. It stays dismissed when it's reported again |

Dismissals and their reasons go into the next audit's briefing, so the Auditor learns what the team doesn't want reported. Findings stay inside Zunft; Knowledge › Findings is the searchable record.

## Learned knowledge

Agents and tools propose what they learn as team memory; nothing they propose is relied on before it is confirmed. An agent's or tool's observation that cites at least `ZUNFT_MEMORY_CORROBORATION` (2) distinct sources is confirmed automatically and recorded in Memory › Automation with its evidence, where it can be undone; anything a person wrote, or an observation without enough evidence, waits for an engineer in Work › To confirm. What you type into Zunft is stored as written; text from tools and agents goes through the model's extraction (a call through the model proxy), which keeps the original text next to the extracted facts, so a reviewer can check the extraction. Confirmed entries expire after `ZUNFT_MEMORY_EXPIRY` (180 days) unless the machine renews them because they are still in use ([Memory](memory.md)).

## Briefings

A briefing is what an agent gets at the start of a run, assembled by plain code with a token budget. For an Engineer task, for example:

- the task and the design it comes from,
- the repository's summary and guideline files,
- the related repositories from the map,
- the services involved, with their owners and dependencies,
- confirmed memory that matches,
- links rather than contents for everything else: the agent fetches more through tools when it needs to.

Each briefing is stored with its run, so you can see why an agent did what it did. Engineers' laptop tools get the same with `get_briefing` for a task, a repository or a service, cut to about 6k tokens to fit a laptop model's context.

## Related

- [Memory](memory.md): what the team has learned, confirmed by engineers.
- [The agents](agents.md): who writes what's here.
- [MCP tools](../reference/mcp-tools.md): how agents and laptop tools read it.
