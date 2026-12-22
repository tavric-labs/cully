---
title: Cully documentation
description: Session intelligence, private memory, recovery and an evidence-based improvement loop around your coding agents.
---

# Cully docs

**One task. Several sessions. A solo meta-harness.**

Cully gives your coding agents a wider view of the work: live session health, loop detection, private recall, recovery and an evaluation loop that proposes improvements you approve. Run Claude Code, Codex, Cursor or another agent from the same browser UI (`cully ui`). Each agent keeps its own reasoning, model and tools.

Cully observes the session, keeps useful context between agents, shows what was checked, and helps you recover when work stalls. It evaluates its setup and guidance every five hours, turns failing checks into proposals, and lets you inspect the results after an approved change.

Use it on your own machine or as an individual contributor on shared infrastructure. Saved memory stays private to your identity. Solo and IC describe those uses; there is no mode flag. Team mode is a conditional future product: it will be pursued only if real adoption and community feedback demonstrate a clear need. Existing [experimental coordination APIs](/team-workflows) are technical foundations, not a promised Team launch.

A [task](/tasks) is the work you want finished. A session is one agent run. Cully keeps browser tasks connected across Claude Code, Codex and Cursor sessions, with goals, workspace state, checks, memory and handoff context. Each agent keeps its own reasoning and tools.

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

## Solo first, with a demand-led roadmap

Cully is built for an individual developer working across agents and sessions. Team mode is a future possibility only if adoption and community demand justify it. The [experimental Team reference](/team-workflows) documents existing technical foundations separately from the current product focus. See [product direction](/product-direction).
