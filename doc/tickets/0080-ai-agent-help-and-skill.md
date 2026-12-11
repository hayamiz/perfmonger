---
title: Agent-facing help output and skill installation
type: feature
priority: medium
status: open
created: 2026-12-11
updated: 2026-12-11
---

## Description

AI coding agents (Claude Code, Codex and others) increasingly run perfmonger on a user's behalf. Typical uses are measuring a benchmark with `stat`, or recording around an experiment and reading the result as JSON. Today an agent has only `--help` and the README to go on. The `--help` output lists flags, but it does not say how to use them safely without a human at the terminal. Several commands are easy to misuse from an agent:

- `live` streams JSON to stdout and never ends on its own unless `--timeout` is given. An agent that waits for it to exit hangs.
- `record` without `--timeout` runs until it is interrupted. In `--background` mode, a later `record --kill` must stop it.
- `play` emits one JSON object per sample. The field names and units are only in the README ("Record JSON schema (short version)").
- `plot` needs gnuplot. `fingerprint` collects host information that may need care before sharing.
- The first sample of a log is a baseline, so derived rates start from the second one.

Add perfmonger features aimed at these agents:

1. **Agent-oriented help output.** A command prints a compact, self-contained guide written for an agent. It covers which subcommands are safe to run non-interactively and how to bound them, the common workflows, the JSON schema with units, the exit codes and the pitfalls above.
2. **Skill installation.** A command installs a skill (a `SKILL.md` in the Agent Skills format) for perfmonger into the agent's skill directory. For Claude Code this is `~/.claude/skills/perfmonger/` (user scope) or `.claude/skills/perfmonger/` (project scope). Agents then load the guide on demand without the user pasting it.

This ticket targets agents that *use* perfmonger as a tool. Agents that develop perfmonger already have CLAUDE.md and doc/architecture.md.

### Design points

- **One source of truth.** Keep the guide as one Markdown file embedded in the binary with `go:embed`. The help output and the installed `SKILL.md` body are then the same text, and both match the installed binary's version. Generate the command and flag lists from the cobra tree so that they cannot drift.
- **Drift test.** A test extracts every `--flag` and subcommand name the guide mentions and checks that each exists in the cobra tree. Planned changes such as the backoff flag rename (#0077) and `--estimate-size` (#0078) then fail the test until the guide is updated.
- **Updates.** `system-update` (#0059) replaces the binary, which leaves an installed skill older than the binary. Record the version in the installed skill, and either have `system-update` refresh it or have the install command report that it is stale.
- **Install safety.** The install command writes only under the chosen skill directory. It refuses to overwrite a `SKILL.md` it did not write unless given `--force`. It has an uninstall or `--print` path, so a user can review the file and place it by hand.
- **Second channel.** This repo already uses apm for its development skills (apm.yml). Committing the same `SKILL.md` under e.g. `skills/perfmonger/` would also make it installable with `apm install hayamiz/perfmonger/skills/perfmonger`, with no binary involved.

## Decisions for the user

1. **Scope.** Default: both the help output and the install command, plus the committed `SKILL.md` for apm, since it is the same file. Alternative: the help output only, at first.
2. **Command names.** Default: top-level hyphenated commands, matching `init-shell` and `system-update`: `perfmonger agent-guide` to print the guide, and `perfmonger install-skill [--scope user|project] [--force] [--print]`. Alternative: a group, `perfmonger agent guide` / `perfmonger agent install-skill`. `perfmonger help agent` is not a good fit, because cobra's `help` takes a command name.
3. **Target agents.** Default: Claude Code at user and project scope. Other agents' skill directories can be added later behind a `--target` flag, once their locations are confirmed.
4. **Language of the guide.** Default: English only.
5. **Optional agent-safety changes in existing commands** (could be a separate ticket). Example: `live` and `record` warn on stderr when stdin is not a TTY and no `--timeout` is given (for `record`, also no `--background` or `--stop-fd`), since nothing will stop them. Default: leave them out of this ticket and decide them after the guide exists.
