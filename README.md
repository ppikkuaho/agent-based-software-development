# Agent-Based Software Development

A software development system in which AI agents collaborate on architecture, planning, implementation, testing, review and deployment.

## 1.0.0 source record — 28 December 2026

Start with the [architecture](core/architecture.md). The rebuilt system is a separate Go module in `core/`. The root module contains the predecessor in `cmd/gui2/` and a separate macOS helper in `cmd/gui2-helper/`.

This record represents all 1,987 development commits, including the predecessor, with parent order preserved. It is not the original Git history. Sensitive material is omitted, including the work log of the first version and changes that could not be separated from private planning. A few passages are reworded in place of quotations, and one machine name is replaced. Some commits may therefore appear empty.

Some historical policy and service files omit machine-specific commands and paths. The affected service definitions lack a launch target, and those earlier setups cannot be reproduced as written.

Where integration patches reproduce upstream material, the required license notice accompanies those revisions in this copy.

Git author and committer identities are neutral. The two original UTC calendar dates are retained separately, with both times set to midnight UTC. These fields neither date the work precisely nor prove authorship.

## How a change reaches main

In the original system, a person describes a goal to a manager agent. The person and the agents decide what to do. A service on the person’s Mac records the work and starts agents.

Agents use `core` commands to open work items, pass them on and read their status by number. The tracker records who has each item and what it waits for. Once its prerequisites are met, a coding agent gets the item in its own Git working tree. It can run tests on a copy on another machine.

The agent submits a commit and a report. The merge queue checks the change against the latest `main`. The item waits until the change lands. A conflict with `main` or a check failure caused by the change returns the item to the same agent with the reason.

The [development principles](docs/principles.md) call for building only what is needed now and testing each part through its interface. The tracker, for instance, can wait for a numbered result without knowing how a machine runs a test.

## Building, checking and operating

Compilation, tests and startup have not been verified on this copy.

- **Compile:** In `core/`, `go build .` targets a single binary for the service and command-line client. The module specifies Go 1.25. Its SQLite driver needs cgo and a C compiler.
- **Check:** Root Go tests do not cover `core/`. Its own `check.sh` combines Go checks with a Python trial using scripted agents. An offline recording is omitted everywhere, with no substitute. Where checks depend on it, test doubles fail to load or staging cannot run. Those earlier results cannot be reproduced from this copy as shipped.
- **Operate:** The binary alone is not an installation. `core/build.sh` also needs a hash-pinned FreeHand archive and a prepared Python environment. The macOS service uses the separate helper. Default agents need an external client, model access and a local router. These, the machine pool and supporting tools are not supplied. The upgrade scripts assume an existing installation.

## License

The [MIT license](LICENSE) covers the project’s own work in this release. Included upstream material is subject to [separate terms](THIRD_PARTY_NOTICES.md).
