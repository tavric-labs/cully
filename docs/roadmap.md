# Roadmap

Cully's current product is the [solo meta-harness](/solo): one developer, tasks across agents and sessions, and private memory. Team mode is a possible future direction only if adoption and community demand demonstrate a clear need; there is no promised launch date. The [Team reference](/team-workflows) documents experimental technical foundations. See [architecture](architecture.md) and [current capabilities](capabilities.md) for the implementation.

[Product direction](product-direction.md) describes feature proposals in detail, with what each reuses and what is missing. This page lists engineering work.

## Team workflow and next gates

These gates apply only if community adoption justifies pursuing a Team product. They are not a scheduled release plan.

The [manual-launch workflow](/team-workflows) implements project roles, atomic claims, task lifecycle/dependencies, board/inbox, checkpoints, reported evidence review, project lesson publication and playbook adoption. Private memory remains separate. Tests cover concurrent claims, access removal, private drafts, stale versions and self-approval.

Next, run the [two-person cross-agent demo](/product-direction#demo-and-commercial-validation) with real signed-in clients, and measure handoff/review usefulness. Add web views, configurable leases/review policies, playbook maintenance, authorized semantic projections and normalized storage as needs emerge. Managed execution remains gated on adapter-enforced capabilities; ranking and comparisons require measured outcomes. See [planned team stages](/product-direction#planned-team-stages). These additions have no release dates.

## Planned work

1. Verify the [team deployment guide](team-deployment.md) with an agent sign-in, tool write and read, full-text search, and Mem0 recall.
2. Measure end-to-end token use, latency and continuity quality with and without `cully_context`, the terminal and the installed hooks (Cully Bench). Improve project and task identity and duplicate handling only from those results, without storing transcripts or giving the advisor an OAuth credential.
3. Extend the shipped pre-tool guards (large reads, repeated failing commands, repeated reads; see [guardrails](/guardrails)) with a small user-written rule format that warns or asks before a risky tool call.
4. Measure advisor latency and project isolation before changing its job scheduling. Coalesce repeated work and use bounded concurrency where measurements justify it.
5. Measure PostgreSQL search plans and Mem0 recall latency. Keep source-record hydration and owner checks in Cully as the system scales.
6. Consider richer Mem0 extraction only with a clear source-to-fact attribution and edit/delete contract. Current projections embed authored summaries with `infer=false`.

Self mode (`cully setup --local`, one SQLite file, no Docker) has shipped; see [Memory store](/memory-store).

Changes to storage and authorization need tests for owner isolation, recovery and failure behavior. The local advisor and terminal must remain usable when the hosted service is unavailable.
