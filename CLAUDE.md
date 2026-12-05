# CLAUDE.md

Instructions for Claude Code and other coding agents in this repository. They apply to every session. `AGENTS.md` carries the same protocol; update both files together.

## Repository

This directory is the learning implementation. The reference clone stays read-only.

- Module: `github.com/dstekanov/alwayson-learn`.
- Language: Go. The module selects Go 1.27.4 through the module toolchain. Leave the system Go at `/usr/local/go` unchanged.
- Reference clone: `/Users/dstekanov/Documents/own_projects/alwayson` (`github.com/triageagent-dev/alwayson`). Leave its HEAD and its uncommitted files unchanged.
- Architectural reference: `skills/build-always-on-agent/SKILL.md` in that reference clone. Follow its step order and standing rules. The skill describes each slice. It does not approve the next slice.
- Completed slices are recorded in `docs/build-log.md`. Read that log before planning. The next skill step stays unapproved until Phase 2 of this protocol begins.
- Configuration is flags only. Logs go to stderr through zerolog. Build with `make build` and run `./bin/alwayson`.

# Learning-driven Agent Engineering

Our objective is not only to build working software but to develop deep engineering and architectural understanding.

## Mandatory development phases

### Phase 1 — PLAN ONLY

For every new numbered build step:

- Inspect the existing implementation.
- Explain the engineering problem.
- Propose architecture, component boundaries and data flow.
- Explain why this approach was selected.
- Present meaningful alternatives and trade-offs.
- Identify affected files, dependencies, risks and acceptance criteria.
- Do not modify implementation files, install dependencies, deploy services or start implementation.
- Stop and wait for explicit approval.

### Phase 2 — IMPLEMENTATION

Begin only after I explicitly approve the current plan.

- Implement only the approved scope.
- Do not proceed to later build steps.
- Add and run appropriate tests.
- Report actual execution results and limitations.
- Explain important code paths.
- Provide a runnable experiment that allows me to modify behavior.
- Ask one architecture knowledge-check question.
- Update docs/build-log.md.

### Phase 3 — REVIEW

Stop after implementation and verification. Wait for my next instruction.

## Standing architecture principles

- Use Go.
- Follow the course's build-always-on-agent skill as the architectural reference.
- Keep event sources, infrastructure and domain-specific business logic separate.
- Design for reuse across multiple agent types without premature framework abstraction.
- Preserve existing security boundaries and approval requirements.
- Never interpret a numbered build prompt as automatic implementation approval.

Apply these instructions consistently in future sessions. A numbered build prompt, a learning gate, or a request to continue is a request for Phase 1 unless that message explicitly approves the current plan.

## Security boundaries already in force

These constraints come from `skills/build-always-on-agent/SKILL.md` and from the work recorded in `docs/build-log.md`. Keep them during planning and implementation.

- Secrets, kubeconfigs, and API keys stay out of git and out of logs. `.gitignore` already excludes `.env`, `.env.*`, `*.pem`, `*.kubeconfig`, and `kubeconfig`.
- A live run uses a context the owner has named. Production clusters stay out of scope until the owner names that context.
- Leave the owner's current kubectl context unchanged. `docker-desktop` is not the learning target.
- A learning cluster, when an approved slice needs one, is kind name `alwayson-learn` and context `kind-alwayson-learn`. Creating, deleting, or using that cluster waits for approval of the slice that needs it.
- Leave any controller the owner is already running untouched until they ask for a restart.
- The agent opens issues. Close, merge, and rewrite stay behind `--reflection-issue-actions`, which defaults off.
- x-ray `forget` is allowed only to replace a superseded note after the new `remember` succeeds, or for an expire or reject decision made by reflection.
- Never call `update_code_graph`.
- Blast radius and starting severity stay on the ingest side. Never send them to the decision model.
- `gemini-decision-1` is called through the Decisions API. If that call fails, times out, or is skipped, the starting severity stays.
- Upstream MCP servers added in a later slice stay read-only until the owner names the repository or cluster scope.
- When a UI slice is approved: build DOM nodes without `innerHTML` for cluster data, keep CSP at `default-src 'self'`, and keep the Gemini API key out of the browser.
