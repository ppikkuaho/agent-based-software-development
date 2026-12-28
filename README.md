# Agent-Based Software Development

You run a software project by talking to a manager agent. Instead of asking a coding assistant for one edit at a time, you describe the result you want. AI agents work out how to build it. The software tracks who is doing what, starts work when its dependencies are ready and checks changes together before merging them.

This system was used to develop itself. Agents working through it planned, wrote and reviewed changes to the system’s own code. Its merge queue checked those changes and brought them onto the main branch.

## From a request to working code

Suppose you ask for a change to an invoicing app:

> Let me download the overdue invoices as a CSV file. Keep the filters I’ve set on the page and leave out internal notes.

The page shows 25 invoices at a time. Should the file contain just those 25? You decide it should include **every matching invoice**. The agents decide how to split the work. Here’s one way it could go:

1. **Work in parallel.** You agree on the columns with the agents. One writes the CSV exporter while another adapts the invoice search to return the matching rows. Each works in a separate Git clone. A third task, connecting the download button to both pieces, waits for both numbered work items.
2. **Catch a mistake.** The search change enters the merge queue. A project check sets up 26 matching invoices but gets only 25. The queue checks against the latest `main`. If `main` itself fails, the change waits. Here the new change is at fault, so the same agent gets the reason in the same conversation. It removes the page limit for downloads only and resubmits.
3. **Put the pieces together.** Once both changes are on `main`, work on the button can start. The queue checks the combined change against current `main`. The item stays open until the commit lands. A separate reviewer can then check the whole download: 26 matching rows, no unrelated invoices and no internal notes.

The result is on `main`. Your project folder updates when you have `main` checked out and Git can fast-forward it safely. This project has used agents to deploy new versions of itself. Merging a change does not automatically deploy an application.

## Following the work

In a configured project, the AI you’re already talking to can pass your request to the manager. In a terminal, `core talk` opens that conversation. You can ask what’s holding up the download or change course, for instance by asking to include the currency of each invoice.

`core list` shows open work. **With person** means an answer is due from you. `core read N` shows the details for number `N`. For a successful change it shows the commit on `main`, not individual check logs.

## Reading and running the code

The [architecture](core/architecture.md) describes the rebuilt system in `core/`. The [development principles](docs/principles.md) explain practices such as testing each part through its interface. The root Go module contains the predecessor in `cmd/gui2/` and the separate macOS helper in `cmd/gui2-helper/`.

This is source, not a ready-to-run installation. Compilation, tests and startup have not been verified on this copy.

- **Build:** `core/` is a separate Go 1.25 module. Its SQLite driver needs cgo and a C compiler. `go build .` there targets the service and client in one binary. `core/build.sh` also needs a hash-pinned FreeHand archive and a prepared Python environment.
- **Check:** Root Go tests skip `core/`. Its `check.sh` combines Go checks with a Python trial using scripted agents. An offline recording was omitted everywhere without a substitute. Dependent test doubles fail to load or staging cannot run, so those results cannot be reproduced as shipped.
- **Operate:** The Mac service uses the helper. The external client, model access and local router for default agents are not supplied, nor are the machine pool and supporting tools. Upgrade scripts assume an existing installation.

## Source record · 1.0.0 · 28 December 2026

This copy preserves all 1,987 development commits and their parent order, not the original Git history. Author and committer identities are neutral. Their original UTC dates are retained separately with times set to midnight UTC. They neither date the work precisely nor prove authorship.

Sensitive material was omitted, including the work log of the first version and changes inseparable from private planning. A few passages are reworded in place of quotations, and one machine name is replaced. Some commits may appear empty. Some historical policy and service files omit machine-specific commands and paths. Affected services lack a launch target, so those setups cannot be reproduced as written.

The [MIT license](LICENSE) covers the project’s own work in this release. Included upstream material has [separate terms](THIRD_PARTY_NOTICES.md). Where integration patches reproduce upstream material, the required license notice accompanies those revisions in this copy.
