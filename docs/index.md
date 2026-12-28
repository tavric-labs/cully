---
title: Cully documentation
description: Cully analyses your coding-agent sessions, shows where they loop, skip checks or stall, and suggests fixes you approve.
---

# Cully docs

**Find what slows your agents down. Fix it.**

Cully analyses your coding-agent sessions, shows where they loop, skip checks or stall, and suggests fixes you approve. Turn on [session analysis](/ui#sessions-and-health) to get health scores and [suggestions](/ui#suggestions-background-jobs-and-the-advisor) from your past sessions. Nothing changes until you approve it.

It is also one browser workspace (`cully ui`) for Claude Code, Codex, Cursor and other coding agents:

1. **Run any agent.** A [task](/tasks) is the work you want finished; a session is one agent run at it. Switch agents and the task keeps its goal, workspace and handoff.
2. **Check its work.** Review changes and checks. The [advisor](/advisor) flags repeated failures and unchecked edits, and [replay](/session-intelligence) shows what happened.
3. **Keep what it learns.** Agents save short [private notes](/memory) on what they tried, what worked and what is next.

New here? Go to the [quickstart](/quickstart), then read [how Cully works](/how-cully-works).

## Start here

| What you want to do | Guide |
| --- | --- |
| Install Cully and run your first agent | [Quickstart](/quickstart) |
| Carry a task across sessions and harnesses | [Tasks and sessions](/tasks) |
| Decide between one machine and many | [One machine or many?](/choose-a-mode) |
| Finish setup in the browser UI | [Set up Cully](/setup) |
| Audit instructions, skills, hooks and memory setup | [Audit your harness](/harness) |
| Add read-only AI roles that review a session and answer questions | [Teammates](/teammates) |
| Inspect lookup overhead and recent output | [Measure token impact](/token-impact) |
| Read your own work on a phone | [Mobile developer preview](/mobile) |
| Update an existing CLI or add workflow context | [Installation and updates](/installation) |
| See how the parts fit together | [How Cully works](/how-cully-works) |
| Advanced: run an agent in the terminal wrapper | [The Cully terminal](/terminal) |
| Replay a session, hand it off or get unstuck | [Session intelligence](/session-intelligence) |
| Put sessions on the record: forensics, review, playbooks | [Use cases](/use-cases) |
| Review and approve what Cully proposes for itself | [Let Cully improve itself](/self-improvement) |
| Know what is built and what is planned | [Current capabilities](/capabilities) |
| Share infrastructure while keeping each contributor's memory private | [Contributor deployment](/team-deployment) |

## Core concepts

| Concept | In one line |
| --- | --- |
| [Browser UI](/ui) | The supported way to give tasks, run agents and see session health |
| [Terminal (advanced)](/terminal) | Optional wrapper with a health bar and advisor panel |
| [Session intelligence](/session-intelligence) | A private journal of what the agent did, turned into loops, health, replay and handoff |
| [Harness](/harness) | Read-only setup detection and historical output estimates |
| [Token impact](/token-impact) | Observed events, estimated overhead and diagnostic comparisons |
| [Evaluate Cully](/evals) | Score setup, harness, the improvement loop, task efficiency, advisor and memory against planted ground truth |
| [Self-improvement](/self-improvement) | A scheduled eval, suggestions you read, apply or drop, and a before/after check |
| [Scheduled jobs](/scheduled-jobs) | Let the Cully daemon start a command you choose once a day, with no separate scheduler |
| [Advisor](/advisor) | A second pair of eyes that warns, suggests and surfaces current agent techniques while you work |
| [Private memory](/memory) | Decisions, attempts, results and session links that outlive the conversation |
| [Agent integration](/agents) | How Claude Code, Codex, Cursor and others connect |
| [Install as a plugin](/plugins) | Add Cully's hooks and skill from an agent's plugin marketplace |

## Run Cully

Solo's default stack runs on your laptop with one stable owner and no sign-in. Shared deployments use [OAuth](/oauth) to identify each contributor and keep records private. Clients discover sign-in from the server; they cannot choose a different owner. See [self-hosting](/hosting) and [contributor deployment](/team-deployment).

## Trust and direction

| Topic | Guide |
| --- | --- |
| What Cully records and what it never does | [Privacy](/privacy) |
| Where Cully is going | [Product direction](/product-direction) |
| Manual service settings and system details | [Configuration](/configuration) and [architecture](/architecture) |

For project work, see [development](/development), the [roadmap](/roadmap) and the [changelog](https://github.com/tavric-labs/cully/blob/main/CHANGELOG.md).

## Who it is for

Cully is built for one developer working across several agents and sessions. Saved memory is private to your identity, on your own machine or on shared infrastructure. Team mode is a future possibility only if adoption and community demand justify it; the [experimental coordination APIs](/team-workflows) are not a promised launch. See [product direction](/product-direction).
