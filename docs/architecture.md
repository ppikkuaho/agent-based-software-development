# GUI 2 technical architecture

## Architecture brief

Start with an interactive Freehand session, a durable association between that session and a project, and the project's own files. Add steering at the point where Freehand prepares a model request. This first milestone needs no factory process. Later, run the factory as one local Go program with separate Freehand sessions and pooled builds and checks. A future client can use the same project operations, session entry points, records and files.

The user decides what to build and what to delegate. A project can exist without production. A user can change direction while production continues. A project manager who is busy with the user must not prevent the production coordinator from handling routine work. A completed ticket, an integrated capability and a satisfactory review answer different questions. Keep their evidence separate.

### Shortest path to working delivery

D170 puts time to a working factory first. Use a walking skeleton, a small working path through the parts that deliver a real change. Build each part only far enough to connect that path. The alternatives are to automate every professional role first, which delays the first test of integration, or to demonstrate only an agent writing code, which leaves delivery untested.

1. **Terminal milestone.** Use the current environment to connect launch, binding, the two files, request delivery and resume (P, S). Check the actual requests. Independently qualify a Go check on a pool worker and a merge onto moving main in an isolated repository. Neither qualification needs steering code. It can expose a missing toolchain, storage or queue problem before it blocks delivery. It is not a condition for accepting the terminal milestone.
2. **First delivered change.** This needs no live steering updates (D172). Connect a real authorized, reviewed, executable ticket to a single claim, a fresh Freehand implementer, one worktree, a versioned check, `dev submit`, the merge, a verified landing and recorded progress. These parts meet at the ticket attempt and immutable submitted revision. Prove a failed integration can return to that same ticket. Keep coordinator acceptance and both reviews if the change completes a stage. The first such change was an assisted trial with tickets recorded by hand; what only it used was removed on 2026-12-24.
3. **Recurring production.** Connect the normal production entry, persistent coordinator, design and plan handoffs, role execution, messaging, independent work, capacity, recovery and stage feedback to those same operations. A normal project still starts production through W, never by inserting a ticket around authorization. Every design assignment that the manager releases starts a designer of its own, so the manager decides by its releases how many work at once. As soon as the manager releases a design, planning and work on it can overlap the next design. The assignment numbers below are not a sequence of mandatory builds.

### Quality goals and likely changes

In order of precedence for the comparison, subject to all agreed requirements:

1. Preserve intent, authority and work. A resumed manager receives both current documents. A draft cannot start production. A crash after submission cannot cause a second start.
2. Keep behavior easy to change. An approved sizing change affects only planner guidance. Changing the Freehand request path or the pool mechanism affects neither ticket format nor the other adapter. A new implementer can find each rule and its check.
3. Deliver independent changes with limited rework and compute. Separate actors can change review behavior and check placement without both editing dispatch. Parallel checks apply to identifiable inputs. Investigate queue growth against delivered capabilities, cost and rework. Hundreds, possibly thousands, of landings per day is a design ambition, not demonstrated capacity.

## Domain map

| Domain | Input and responsible actor | Result another domain may use |
|---|---|---|
| Project direction | The user explores, starts a project and works with its manager. | The agreed design, source decisions, authority and current work. Project creation binds the conversation. Production requires a separate user decision. |
| Conversation | An interactive user, authorized agent or running job needs a particular conversation. | Freehand preserves that session. Context delivery changes what it sees. A message can wake a recipient without authorizing work. |
| Design and planning | The manager submits the authorized assignment. The architect, designer and planner make different professional decisions. | Released design work defines capabilities. The plan identifies work and dependencies. An executable ticket can still be ineligible. |
| Execution | A role has eligible work and capacity where required. | One owner works or waits, with an identifiable session and outcome. A claim, a session and a capacity charge have different lifetimes. |
| Development and integration | An implementer changes a worktree and submits evidence. The merge checks the combined version. | Results identify specific inputs. The merge ends active implementation. A passing candidate can land. A failure observation does not establish cause. |
| Acceptance and feedback | The coordinator assesses the integrated capability. Independent reviewers investigate use and code. | Acceptance starts the reviews. Dependent work waits for the merge, not for acceptance. Findings can lead to corrective work. The manager assesses departures and discusses worthwhile improvements with the user. |

## Structure comparison

| Candidate | What stays simple | What happens in the change scenarios |
|---|---|---|
| Separate scripts per role passing documents | A launcher plus ordinary files can serve the terminal milestone. Each script can change its own instructions. | Concurrent scripts must agree who may start, what a release covers and when a submission frees capacity. Separate file writes permit a restart between those effects. A common claim, handoff and session implementation would be needed. Keep this simplicity for launch. |
| One controller that interprets the entire workflow and owns a common board | It can order changes and show current status in one place. | Every new review rule, integration result and role exception touches the same controller, status vocabulary, tests and instructions. A session waiting for an answer and a submitted ticket require different accounting. Board position alone does not describe either. |
| One local program with components organized by responsibility (selected) | Components call each other directly. A shared runner handles execution. Related work updates can commit together. | Only admission needs the rule for counting corrections. Only landing needs to know how to group candidates. Changes to a shared result still require coordination between its producer and consumers. Local ownership precludes transparent migration of a session to a different machine. That is not an initial requirement. |

A distributed service per role would add remote ownership, versioned protocols and failure recovery before any need to place sessions remotely. The compute boundary already allows other machines to do substantial work. Carry forward the GUI 1 examples of mistaken input, stalled workers and lost receipts. Do not copy its Claude-specific screen recognition, step rules, board journal, Rust builds or testing policy (readiness assessment).

## Components and modules

A component is a Go package boundary when its code is needed. A module below is a responsibility inside that boundary, initially ordinary private code or existing material. It need not become a package, service or file. Direct calls follow the dependencies below. A small command entry point connects callers to these components. It can pass a result to another component but cannot decide a release, select a candidate or change capacity. No shared mutable board object crosses a boundary.

| Component | Module and the decision it owns and hides | Depends on | Consumers and likely change | Contract |
|---|---|---|---|---|
| Project | Records: identify a project, bind its workspace and manager, locate the design, source decisions, templates and evidence. | Local files and the supplied session reference | Clients, manager, Sessions and Work. A project changes layout or practice. | P |
| Project | Steering: locate the two files, read revisions, distinguish a known manager write and detect a stale edit. | Records and ordinary files | Manager, user, coordinator and Sessions. A second editor appears. | P, S |
| Sessions | Freehand access: start and resume the intended conversation, deliver context, observe activity and collect outcomes. | Project and Freehand | Terminal, later client, runner and delegates. Freehand changes request or compaction behavior. | S |
| Sessions | Contact: address messages, preserve agent origin, retain pending input, report delivery and check delegated sign-out. Execution decides when to wake a recipient. | Freehand access and project association | Roles with communication needs and runner. A busy session needs a different delivery route. | M |
| Work | Handoffs: associate authority, release and review with the affected version. Maintain stage criteria references, planned tickets, executable details and dependencies. | Project references and local production state | Manager, architect, designer, planner and admission. A design changes or a dependency clears. | W |
| Work | Admission: decide eligibility, record assignments, account for capacity and pauses. Derive demand for preparable work from the same dependency facts. | Handoffs and operating settings | Runner, planner and coordinator. Demand or correction policy changes. | A |
| Work | Outcomes: record submission, landing, acceptance, reviews, findings and their resolution. | Handoffs and admission, within Work | Merging, coordinator, manager and reviewers. Evidence needed to close a finding changes. | L, F |
| Execution | Runner: check eligible work on events, hold ownership across waits, prepare a role's environment, start or resume it and report activity. | Work, Sessions and Development for implementation | All jobs. Local process supervision changes. | M, A, R |
| Execution | Role material: supply approved per-role guidance and execution settings. Timing: determine which review or refresh is due. | Approved role sources, project settings, activity and project state | Runner and session caller. A planner instruction or refresh strategy changes independently. | R |
| Development | Workspace: prepare and retain a ticket worktree, name the commit that is handed in and reclaim unused storage. | Git, project location and disk information | Runner, implementer and reviewers. Cleanup changes. | D |
| Merging | One line of submitted commits for main: join each with main, check it, move main and record it. How a check gets its files and when a pass counts again. The tip of main, a published version and how it was checked. | Work and Project | `dev submit`, `gui2 submit`, the watcher, coordinator and reviewers. Another place for checks or taking several changes together. | D, L |

For status, the entry point asks each owner about its own facts. It joins them by project, job, session, ticket, attempt, run and candidate references as applicable. A read cannot trigger acceptance. Observations and historical evidence are not another writable view of current work.

`gui2 status WORKSPACE` is that page, for a person. It shows names and titles, and no ID of a commit, design or session. The command joins, words and lays out; what a fact means is decided by its owner:

| Fact | Owner |
|---|---|
| Progress, tickets, orders and their reasons, open decisions and findings, what each role owes, messages not taken with a known reason | Work, all from one snapshot |
| Who is at work at this moment, and whether a process continues production | Execution, `Presence`, from the locks |

- *Looking disturbs nobody.* `project.Held` asks the system who holds a lock and takes none. Taking one for a moment, as before, could refuse a start or leave a message to a runner that did not exist. This works on macOS, where GUI 2 runs. Elsewhere it still takes a shared lock for a moment.
- *Nobody at work.* Records and locks cannot be read in one moment, and between two turns nobody holds a lock. So the page says that work is left alone, or that production has stopped, only if two looks 0.3 s apart agree. It looks at most five times.
- *The first line* calls a project finished from Work's records alone. If one of those could not be read, it says neither finished nor unfinished. If nobody works and nothing continues production, it names `gui2 continue` whenever that would tell or assign somebody something, also if a decision is open: whoever has to decide may not know yet. Execution answers that (`Untold`) by telling and assigning in the snapshot, by the rules of the real look.
- *What cannot be read* is named with the reason in its place, and the rest is shown. Without the records there is no page, and the command fails.

Work answers such questions from a snapshot: a private copy of the project's database in the memory of the process that asks. The original is only read, also if another build made it, and what the asking build needs and it does not have is added to the copy. It is gone with the process, however that ends. Every question can be asked of it, and nothing recorded in it reaches the project. Making it can wait for a process that is just recording something, and holds up the next one for milliseconds. If a process was killed while recording, the copy is refused with that reason until a command that records has repaired the database. A project before production has an empty snapshot, and asking creates nothing. If `settings.json` says that production has begun and the database is missing or has no entry, there is no snapshot but an error.

| Question to Work | Answer |
|---|---|
| Progress | The design assignments of the current architecture, where each one is, and its stages. A stage of a replaced design only while something of it is open |
| StageProgress | One stage: planned, in work, ready to be judged, accepted or closed, and what keeps it from being closed |
| Tickets | Each started ticket that is neither merged nor withdrawn: with its implementer, waiting for an answer and from whom, submitted while its change is in line for main, or halted by a hold or return of its design. A ticket that the merge queue refused under an earlier build, and that nobody returned, is shown with its implementer |
| Orders | Each order that waits for an implementer, of a ticket that a current plan has, of a correction or of a ticket that was reassigned, and the reason its claim was refused, planned tickets without an order, the pause and the implementer places |
| Decisions | What the manager and the coordinator have to decide now |
| OpenFindings | Findings that no decision has ended |
| Duties, Due, Agents | What each role still owes and whom it asked, the roles about to start, and every role that was started, with names |
| Untaken | Messages that were not taken although somebody tried, and the reason |

*Closed* is one rule, in StageProgress: the stage is accepted, every review of it has reported, every finding has a decision that ends it, and no ticket of it is open. Dismissed, deferred, closed, or corrected and rechecked as met end a finding. An unmet recheck that arrives after the decision opens it again. *Ready to be judged* is one rule too, which the message to the coordinator and the page both ask: every planned ticket of the stage is on main, its design is released, and nothing ordered for it is open. The reasons why orders wait are those of the real claims, which `Ready` makes too and takes back. `Judgments` is what somebody has to be told once and keeps settled matters, so it is not the list of open decisions.

### Deployment and storage

Use Go for the factory, including local commands and runner, as agreed in GUI 1 D657. Go supports direct package calls, process control and checks on Linux. Use typed Python only for an approved change inside the existing Python Freehand harness, where the model request is assembled. Check that boundary with actual Freehand input and output. Leave the graphical language open. The proposed engineering target is Beck's “make it right”: deliver a working path with behavior checks and simple boundaries. Optimize bottlenecks from measurements. No performance target has been demonstrated.

At first use, the project owns its files and a small persistent binding. Freehand owns its session history. No new server, factory database, transcript copy or polling process is needed. Use one canonical project workspace for live records. A ticket worktree's copy of a project document is not a second steering channel. Pin design and decision references for review so a later edit cannot change the basis of an earlier release.

For concurrent production I propose one local SQLite file per project outside the worktrees. It holds operating facts such as assignment, release, attempt and receipt references, never the editable steering text. Ordinary transactions and unique identities let Work decide the last slot and record its assignment without races. Per-job files would need common locking and reconciliation across files. Replacing a single JSON file atomically could serve one case, but each claim would read and rewrite unrelated work and history. Avoid a temporary second implementation. Use the existing tool receipts directly when only testing an adapter. Keep model activity, Git and pool calls outside transactions. Check driver build cost and pool compatibility before adopting SQLite.

Two builds can use the same records at the same time, so records only gain. Opening looks for missing tables, indexes and columns without a write lock and adds them only if something is missing. Otherwise it writes nothing. Each connection makes its build's views as temporary ones, and views in the file are not used. An existing table changes only by a new column that may be empty or has a default, because the other build writes rows without it. If a column breaks this, the project does not open. A new unique index or a tighter condition on an existing table is a changed meaning, and gets a new table. One index was removed all the same: `one_active_designer`, which allowed only one design at a time. Opening removes it where it still is. A build that defines it and adds whatever is missing would put it back, or not open the project while two designs are under way. This was possible because no such build was in use: `b586113`, the one in use then, brings a project to its definitions once and does not look for the index again. Only a project that it has never opened gets the index from it, and does not open there while two designs are under way. A build between the one that adds missing parts and this one must not go into use. A field or role in `settings.json` that a build does not know is ignored, also if it is misspelt.

## Interface evaluation

| Common case | A | B | Selection and reason |
|---|---|---|---|
| 1. Bind and resume | 23–28: open, establish, record and reopen by binding. | 28–33: same, distinguishing launch directory from workspace. | Use the common flow and B's distinction. A folder search cannot identify a live conversation. A future client reuses this boundary. |
| 2. Live steering | 38–49: Project selects current revisions. Sessions acknowledges individual inclusions. The final snapshot is the cutoff. | 39–58: Sessions prepares at transport handoff. Cooperating writers preserve unseen saves or conflict. | D171 excludes intermediate history. Defer live edits (D172). The proposed notice would let the manager read the latest file instead of injecting its text. Neither proposal proves authorship of arbitrary shell writes. See S. |
| 3. Authorization and release | 53–59: begin returns the first job. Offer and review release individual assignments. | 64–70: a production reference, the same holds, and attention to work already started after a revision. | Use A's job as the result, without a second production identity. Use B's affected-work check. A single approval flag can release unreviewed content. |
| 4. Competing work and reply | 63–75: reserve the next job in one call, then obtain a process lock. | 76–88: inspect a candidate, lock it, then recheck and take. Both keep the assignment through a wait. | Use B inside the runner. One more private lookup avoids reserving a job the runner cannot own. Admission still decides once. Hide the race from role callers. Both require investigation after an uncertain exit. |
| 5. Check, edit and submit | 81–86: look up the prior receipt before recapturing a changed tree. | 94–98: same versioned result, with whole-input coverage when narrower reuse is unproved. | Use both. A single durable submission frees capacity and supplies pending work. Do not add a dependency analyzer or send a second enqueue from the implementer. |
| 6. Failed integration and later finding | 90–95: attempts, cause and closure are separate. A missing original reviewer is visible. | 104–111: additionally tests late results and superseded acceptance evidence. | Use B's revision checks with A's separate pre-merge correction and post-merge finding decisions. Combining completion and acceptance would release an unverified capability. |
| 7. Simultaneous changes | 101–106: trace instruction, demand, placement and grouping to owners and actual use. | 119–124: also locates the sizing guidance already in the design. | Use B's source check and A's separation of scheduled review timing, review triggers and reviewer guidance. Otherwise the persistent planner could receive an old target after the instruction changed. |

### Mechanisms and simpler alternatives

Use existing project documents for decisions and Git's own operations where they satisfy L. The following comparison specifies when extra mechanisms earn their cost.

| First use of mechanism | Simpler alternative | Observable difference |
|---|---|---|
| Terminal: bind the live session by full identity | Continue the latest session in the folder. | Another task can become the manager. |
| Later live edits: detect changes and identify manager saves | Load only at startup or compare files after a command. | A mid-command save is missed or misattributed. An unseen edit can be overwritten. |
| First implementation: retain the assignment and hold a process lock | Use a status field alone or a lock alone. | A dead owner can leave a stale claim. A released lock cannot show whether work was submitted. |
| First delivery: keep an isolated worktree, immutable check input and one submission receipt | Run against a live folder and enqueue separately. | Other edits change the tested source. A crash can release capacity without leaving a submission or cause a second enqueue. |
| First integration: check the combined candidate | Trust only the ticket's check. | Two changes can pass separately but fail together. |
| Normal production: separate persistent coordinator and a runner independent of role policy | Use the interactive manager for every routine event and put workflow rules in the runner. | A design discussion can stall daily work. A prompt change can require a dispatcher change. |
| Contact and review: retain addressed messages, review revisions and original sessions | Send fire-and-forget messages and use one approved flag. | A busy agent misses a reply. New content inherits an old release or one finding holds unrelated work. |
| Stage delivery: distinguish acceptance, parallel reviews and targeted closure | Treat the last ticket as acceptance or require review before release. | A criterion can go unchecked, or eligible work waits for a review that does not decide acceptance. |
| Repeated production: keep cheap operation facts and separate due times | Collect only final ticket counts or use one periodic wake. | Rework and waiting become indistinguishable. A cache refresh can cause an unnecessary review. |

## Selected contracts and scenarios

These are logical calls. Only `dev submit` is an agreed command name. Use the actual project and session association and, when applicable, the current assignment. Do not infer authority from a message body or an unverified caller-supplied role. An agent interprets the user's words against the charter. Software can check the role, subject, decision reference and revision. Those checks cannot establish user intent. Freehand commands run with the account's permissions. This design assumes cooperating local actors, not security isolation by a worktree or prompt.

For decisions about content, refer to a retrievable revision, for example a Git object or retained result. A path alone can change underneath a review. For a recorded production transition, save the effect and receipt together. A repeat with the same identity and input returns its receipt. A conflicting repeat identifies the changed input. Ordinary steering files have no receipt history. After an uncertain save, reread the file and reconcile the change before writing again. If an external effect is uncertain, look up the original operation and investigate before retrying. No promise of a single transaction across processes, Git and the pool is needed.

The letters name the contracts, here and in the other documents. Each stands in one file, S in two:

| Contract | File |
|---|---|
| P. Project establishment and access | [internal/project](../internal/project/architecture.md) |
| S. Delivery to the manager | [internal/project](../internal/project/architecture.md): reading and saving the steering files. [internal/sessions](../internal/sessions/architecture.md): bringing them, and notices of an edit, to the manager |
| M. Delegation and messages | [internal/sessions](../internal/sessions/architecture.md) |
| W. Production and reviewed handoffs | [internal/work](../internal/work/architecture.md) |
| A. Admission and demand | [internal/work](../internal/work/architecture.md) |
| R. Execution and recovery | This file, below |
| D. Workspace and checks | This file, below |
| L. Submission, landing and correction | This file, below |
| F. Acceptance and findings | This file, below |

### R. Execution and recovery

Use one shared local runner. A production process can handle project commands and check eligible work immediately after a change. When separate worker commands need to reach it, a local request connection suffices. Incoming work is already in Work. No broker or scheduler per role. At startup scan durable outstanding work before accepting fresh starts. Keep decisions short and do not block dispatch while sessions run. The same runner chooses the role's settings, prepares its inputs, starts or resumes the intended session and records the outcome. Use a fresh implementer for a new ordinary ticket. Supply the operative approved guidance to persistent sessions too, marking a changed revision as replacing the earlier one. Model and effort settings stay separate from prompts. D216 sets the model for GUI 2's own agents. It is a setting, not an immutable factory routing rule.

An assignment that one command ends says so in one sentence, "It ends with COMMAND PATH.", in the owner's words. PATH is the project's workspace, also for a reviewer that works in a checkout. One rule in `internal/execution/notices.go` says which command it is: `gui2 architecture offer`, `gui2 design offer`, `gui2 plan record`, `gui2 review record`, and `gui2 review recheck` for the check of a fix. Three places ask it:
- the first input of architect, designer, planner and reviewer, on a line of its own between the role's instruction and the assignment;
- the reminder to one of them that stopped;
- the messages that return an architecture or a design, or give the planner a further design, as their last sentence. The message about a fix to check names its command already.

The coordinator, the implementers and the two proposal sessions do not get the sentence, and neither does the request for more orders.

While `T` waits for the planner, Work keeps the assignment, and the runner ends. The answer gives the same session another turn, as for any stopped session. Count the outstanding assignment until the merge. The session can survive both ownership and active work. Check assigned work periodically and wake an investigator on apparent inactivity. The suggested minute is not a timeout. On restart leave a live owner alone. If the lock is free, compare the saved assignment, session, surviving tools, worktree and submission receipt. Continue a known submission. Resume only once the earlier activity and effects are accounted for. Otherwise hold for investigation. In check 3c termination and forced kill left child commands alive. Lost ownership is not proof of a safe retry.

*A turn that was cut off goes on.* Freehand notes when a turn begins, with its first answer, and when it ends. A conversation without a window whose turn has begun and not ended, and which no process has, was cut off (`sessions.WasCutOff`); a first turn without an answer has no note and counts too. At its regular look the watcher tells it so and gives it another turn, whatever it was about, so nothing is recorded about what it was doing. The text also names the output of a command that was running. It is told once: if it is cut off again before an agent has written to it, the coordinator is told and decides, and for the coordinator itself the manager. The same if its process dies before the first answer: then it cannot be reached. An implementer whose ticket was withdrawn or taken away is left out. During a pause nobody is told; it follows afterwards. After a crash or a change of builds, the first command that continues production sets it off. The manager's own conversation is started by a person only. The reminder is for an agent that ended its turn with its work open.

While `app/trying` is there, the build that `app/current` points to leaves the path of the log in `app/starting` just before it starts Freehand, and removes both files when Freehand reports the conversation (`internal/execution/proof.go`). So `keeper.sh` can tell from outside a build that cannot start an agent.

The manager can pause or resume affected work within authority. The project authority rules govern changes to order, investigations, resource allocation, operational settings and escalation. The coordinator runs the scheduled production reviews and can suspend them during inactivity. Recheck pause state before launch. A project pause or stop suspends autonomous starts, wakes, integration, reviews and refreshes. Preserve results of operations already in flight and report unfinished activity. Opening a terminal does not authorize restart. The coordinator judges operational inactivity and stalls. The manager judges project inactivity. Configure reviews and per-role refreshes separately. Combine coincident calls and skip refresh when normal activity suffices. The 55-minute default selects neither recipients nor review intervals. Cache expiry does not remove a session. Later cache tracking can replace just the timing calculation.

### D. Workspace and checks

`workspace(assignment, base)` creates or recovers a separate Git worktree. An ordinary pre-merge correction keeps the ticket’s worktree. A linked post-merge ticket needs its own. Before reusing a session, verify that its actual shell directory and submission target match the new assignment’s worktree and base. Freehand can restore its saved directory regardless of launch location. If the match cannot be established, start a fresh implementer for the linked ticket with the relevant earlier evidence. Give a fresh implementer the short order, the relevant requirements, role material and project access. Assignment and architecture limit edits. The implementer can read the entire project. Allow ordinary lightweight shell work. Do not classify every command.

Once a stage is closed, the regular look removes the worktrees of its tickets, also those of implementers a ticket was taken from, of its reviews and rechecks with `git worktree remove`. `Work.Done` names them by the one rule for a closed stage, also those of replaced designs. A worktree that serves two stages goes with the first that is closed. One stays while its agent has its turn, if `git status --ignored` shows anything, if its commit is not on main in the repository of main, or if one of these cannot be told. Nothing shows why. Before the removal `refs/gui2/worktrees/…` in the project's repository keeps the commit. Before a message gives an agent a turn, a worktree that went is made again from it at the same path and commit, on no branch, and a later look removes it again. A recheck's comes back with `gui2 review checkout`. A failed removal is in `continue.log`, a failed restoration in `gui2 message sent`, and a later look tries again. What a process that an agent left running writes there after the removal is lost.

An implementer tries its part in the worktree, with the commands of the project. All worktrees of a project and the checks before a merge share one cache of compiled code (`merging/gocache` beside the records); the runner sets it for each implementer. Nothing else is recorded about such tries. What counts is the check of `dev submit` (L).

### L. Submission, landing and correction

Main has one way in: `dev submit`, for a ticket, and `gui2 submit WORKSPACE REVISION`, for a commit without one. Both put a row into the table `merges`, start `gui2 merge WORKSPACE` and wait for the outcome. The project needs no file for it but `pipeline.json`, and not even that if it has a `go.mod`.

`gui2 merge` is one short process per project. It holds `merging.lock`, takes the commits in line one after the other, oldest first, and ends when none is left that it has not looked at:

| Step | If it is stopped here |
|---|---|
| 1. Is the commit in main already? Then record it, step 6 | |
| 2. Join it with main, in the repository of main. A conflict refuses it with the file names | Nothing has happened |
| 3. Ask Work, and note the joined commit in the row. From here until the try ends, the ticket cannot be withdrawn or reassigned | It is not in main, so it starts again |
| 4. Run the checks of the joined commit | Starts again; what has passed counts |
| 5. Ask Work again, then move main, only from where it was read | Step 1 finds it in main |
| 6. Record the submission, the landing and the completed ticket in one transaction | Step 1 finds it in main |

- *Refused* is a conflict, a failed check that main passes, a wrong `pipeline.json`, or a ticket that was taken away. The attempt stays open, and the implementer submits again. Nobody else has to act.
- *Waiting* is a pause, a hold or return of the design, a main that does not pass the check either, or a merge that could not be done for a reason outside the change. A pause does not hold back a commit without a ticket. The watcher's regular look has everything in line looked at again, and so does each merge. An implementer whose change is in line is not reminded, and keeps its place.
- *The same commit again* goes on with its row, or is a new try after a refusal. Another commit takes the place of one that waits, but not of one that is being merged.
- *Main does not pass.* The coordinator is told once for each commit on main and each check that it fails, with the place of the output.
- *Main is guarded.* `gui2 merge` puts a hook into the repository that refuses every push to main. It removes lock files that a killed `git update-ref` left, because only it moves main.

`pipeline.json` names the checks under `fast`: a name with `run`, a shell command, and if needed `uses`, the files it gets, and `inputs`, files beside the archive of Go modules, found in `$OFFLOAD_INPUTS`; `on`, `mac` or `linux`, if it can run only there. Without `uses` it gets all files. Without the file, a project with a `go.mod` gets `go vet` and `go test`; any other is refused and told what to write. All checks run side by side, each in a kept folder with nothing but the files it names and an empty home. The files, the command and the inputs together name a pass, and what has passed is not run again. The tools of the Mac, such as Go itself, are not part of that name. If one fails, main's own check of that name runs once on main alone, to tell a fault of the change from one of main.

*The time limit* is three times `budget` in `pipeline.json`, in seconds, 60 unless it says otherwise. It is no verdict. A check that does not end in time is made once more, in another place if there is one, and refuses the change only the second time. It never leads to a check of main, and main counts as sound if its own check does not end in time.

**The places.** A check runs on a worker in the pool or on this Mac, whichever takes it first. `internal/merging/worker.go` chooses; `worker.sh` is the one script for all places. It gets the folder and the tools as arguments and starts the command from an empty environment.

- *Who takes it.* Each entry of `Workers` in `settings.json` is asked in turn, then this Mac. A worker that is busy for two seconds, does not live or cannot be reached is passed over. Whatever ends without the status of a check, a lost connection or a worker that was taken away, says nothing about the change, and the next place starts it anew. A check that runs only on Linux waits for a worker as long as its limit; then the change stays in line.
- *The worker* is one background job of the pool with four cores that can be taken away at any time. It does one check after the other in its scratch folder, touches the file `alive` there and ends after 30 minutes without a check. Compiled code, Go and the inputs lie in the folder that the pool keeps for a project on each machine. The pool clears it away 72 hours after its last use, or an hour after it when the disk is nearly full.
- *Asking* is one SSH connection. The worker says which inputs it does not have; the files, these inputs, the command and the script go there, and the output and the status come back. Nothing else leaves this Mac.
- *Keeping workers.* `Workers` lists places by the names of the pool, for example `["any", "any"]`; without it this Mac does everything. The regular look starts `offload` for each entry whose client does not run. The client keeps the lock `merging/worker-N.log.lock` until its job ends, and the pool's start lines in `worker-N.log` say where the job is, also after it was moved. A client that lost its connection is replaced; the job it left ends by itself. No worker starts while the Go for Linux is of another version than the installed one.
- *What a killed merge left.* Each check on this Mac has the locked file `running` of its folder open, and so has what it starts. The next check there first ends the process groups of whatever still has it. If the lock is not free after five seconds, the change stays in line. A program that Python started in a session of its own is not found.
- *`dev run -- COMMAND`* takes the files of the worktree as they are, without what Git ignores, through the same places and prints what came out. It is no evidence for a merge.

What others read keeps its form: a merge leaves the rows in the attempt, `landings` and `completions` that it always left, with the folder of the checks' output as evidence. A refused or waiting try is only in `merges`.

**Long tests** stand under `long` in `pipeline.json`: a name with `run` and `every`, which is `"merge"` or a time like `"24h"`. `build` beside them is the command that makes the build. A project without `long` has none of what follows. When a test is due, the watcher starts `gui2 long WORKSPACE`, at most one per project. It takes the newest main, builds once, and runs every due test on it, one after the other and at low priority. A test gets a fresh checkout, the folder of the build in `$GUI2_BUILD`, `$OFFLOAD_INPUTS` and the real home. Merges do not wait for it.

- *Due* is a test if main is newer than the version of its last run, and it failed there, or `every` has passed since that run began. A test without a run is due.
- *Each run* leaves a row in `trials` at its end: pass, fail, or unknown for the exit status 75, which wakes nobody. Two hours are the limit; what takes longer has failed. After a kill or a pause there is no row, so the test is still due. The next round first ends what a killed one left running.
- *The build* is the first test, with the name `build`. If it does not pass, the others do not run before the next merge. A new build that passes removes the older ones, except one that a running command names.
- *A failure* is told once, with the merges since the last pass. The watcher finds the failed rows that no message is about, so neither a pause nor a kill loses one. The test engineer gets it, or the coordinator as long as there is none.
- *The watcher stays* while main has a version that a long test has not judged.

**Records of the merge queue.** Earlier builds merged through a separate landing tool. Their attempts, landings, causes and investigations stay as they are and are read where a merge of today would be: in reviews, fixes, stages and history. A ticket whose submission was still in the queue cannot be taken from its implementer, because it could still get to main there. One that the queue refused, and that nobody returned, can only be reassigned or withdrawn. So before a project changes from such a build to this one, or back, no agent has a turn, the queue is empty, and no ticket is submitted and not yet on main: neither way sees what waits in the other. `QueueState` in `settings.json` is read by no part of this build.

### F. Acceptance and findings

`stage(stageRef)` returns the applicable criteria, delivered revisions and implementation and integration evidence. If resume with a second session has not been demonstrated, the coordinator requests that check. `accept(stageRevision, integratedVersion, evidence)` records the coordinator's judgment when the criteria hold. It makes two independent review jobs due together, once for that acceptance, which ticket completion alone does not. Dependent work does not wait for it (A). A stage can be accepted before one it needs: whether it can be judged yet is for the coordinator. If the judgment finds a gap, a correction follows, or somebody takes the dependent ticket away. Review does not hold landing or dependents. The manager can request earlier or additional code review.

A review gets the assignment in force when it is claimed as the original requirement. If that changes while the input is put together, the claim is refused and the next look starts the review with the new one. The criteria and design stay those the stage was accepted under. If the assignment changed after the manager last released that design for planning, the review also gets the assignment in force at that release and each later change with its decision and time. So it can tell a defect from work that was right when it was designed. A release of the same design after the change means that it was compared with the new assignment. Work keeps the order of changes and releases itself and does not read it from the clock. A review that has started keeps its input, and a recheck keeps its order and closing condition.

The merge of a ticket without a design asks for one code review of exactly the merged version, in the transaction that records the merge, whoever records it. The reviewer gets the reason as the design, the acceptance as the criteria and the newest architecture that was offered. There is no design assignment and no trace, so those fields are empty. No QA follows. The manager can request a further code review as for a stage. A finding is decided, corrected and rechecked like any other. Its fix is an ordinary fix, whose merge asks for no review.

A review's input also has `MergeCheck`: the folder with the output of the checks of exactly the reviewed version, and the outcome `pass`. `gui2 review checkout` gives the same for the version of a fix. A check that had passed before for the same files was not run again and has no output there. Merging finds the try by the merged commit in `merges`; the entry point passes the question to Execution, which puts the answer beside Work's input. If main did not get that version this way, for example because an earlier build merged it, the outcome is `missing`, with the reason if there is one, and no other version's check stands in for it. It is a fact, not a judgment: it starts no check, changes no record and never holds up a review.

QA explores actual use by people, agents and components against original requirements, examples and functional criteria. Check for incorrect, missing, extra or unnecessarily difficult behavior. Distinguish required supporting behavior from speculative additions. Use the ticket and implementation report to find gaps in verification. Code review examines related changes, module depth, coupling, file organization, readability, ease of change, unnecessary complexity, test value and disclosed refactoring. Explain the effect and proposed improvement without repeating QA. Each records what it examined, evidence, consequences, gaps and conclusion. Compare findings with the quality floor, without scoring. The coordinator decides routine investigation, deferral, dismissal or correction. Significant departures or unresolved questions go to the manager, who assesses any pause and seeks user approval for design changes. The manager evaluates and discusses worthwhile improvements above the floor. No ordinary pass notification. Discovery is a separate later function.

`assess(finding, disposition, closingCondition)` records the unmet condition, evidence and practical consequence for a fix. After merge create a new linked ticket, never reopen the landed attempt. The coordinator can assign a simple fix directly, favoring useful retained context. Route broader work through planning or design. After normal verification and landing, the original reviewer rechecks the agreed condition and directly affected behavior. Close when met, assess new observations separately and return unresolved evidence to the responsible coordinator or manager. Missing reviewer access is a gap to resolve. A preference for another implementation is insufficient to reopen the finding.

What each outcome of a finding means is said once, in the table `outcomes` in Work (`findings.go`): dismissed, deferred and closed end the finding; referred and under investigation leave it open; correct leaves it open until the recheck meets the condition. Once referred, a finding is the manager's. An outcome that is not in the table is an error and never counts as ended. Deciding, telling and closing a stage ask this table, and the status page shows what they answer.

## Change and evidence

### Concurrent changes and observable effects

Use the module map as the index. The guidance, setting or operation named below is the operative source. This document and the decision log explain why. Do not copy tunable values into callers, test fixtures or role templates. When a rule changes, find its real consumers from the map, inspect the change and check the effect there (D83, D86). No feature registry or automated change propagation system is required.

| Change | Edit and owner | Consumers, collision and observable check |
|---|---|---|
| Adjust ticket size with user approval | The initial guide is guidance, never a deadline. Use one approved source for the live planner instruction and link to it. Do not copy the target into a second maintained default. | Change that one instruction. Inspect the persistent planner's next relevant input for the new guidance, with no competing target. No change to demand, capacity, launch, ticket shape, QA or other instructions. Historical decisions retain their wording. |
| Change replenishment independently | Change the demand rule in Admission, or one coordinator setting if the parameter already exists. | Hold capacity and dependency examples fixed. Inspect the resulting quantity and reason as received by the planner. Its sizing guidance stays unchanged. Note the rule in its own tests and reference, with no numeric copy in an order. |
| Change where checks run and review scope at the same time | One actor edits Merging and its checks. The other edits the relevant approved review material or Outcomes trigger and its acceptance example. | Inspect where the same command ran and which reviews started for a completed stage. No shared runner edit. A change to what a result means requires coordination at D, not two interpretations. |
| Take several changes together | Merging changes the line and its combined-version test. | Reconcile every included attempt to the checked tip or failure. Keep the submitter, reviewer and planner independent of group size. |
| Change manager context delivery while adding a client | Freehand access owns delivery. The client uses Project and Sessions. | Compare actual requests for the same edit through both paths once available. The actors must coordinate if the steering write contract changes. |

Likely shared edits remain in the local entry point, Work's data definitions and the agreed design itself. Keep behavior, examples, instructions and tests beside their owners. Use the same public operations from each client. Implementers separate independently changing responsibilities into files within a module. Code review checks the result (D51). The planner checks overlap in code, tests and documentation, groups work that must change together and schedules prerequisite changes early. It considers unmerged and ongoing work before detailing a ticket. It does not impose path locks, inject every other worker's plans or force separate tickets per module. Measure actual conflict and rework before adding coordination.

### Operating evidence

Keep cheap facts with the operations that already know them: source decision and release references, job and role, session and effective settings, waits, check input and environment, result and logs, submission, candidate, failure and cause, acceptance, reviewer finding and disposition. Link rather than copy detailed evidence. Include time with offset and available duration, tokens, requested and observed resource use. Distinguish missing measurements from zero. Do not make a new collector a prerequisite for delivery.

Keep objectives, requirements, authority, priorities, significant decisions and current concerns in the manager's working context. Use the same project sources to restore them after a context reset. Let both roles query progress, active work, dependencies, use of resources, metrics and issues. For investigation, follow references to source, detailed designs, agent conversations, runs and history. Routine contact passes the decision and its basis rather than the whole conversation. Recorded ideas do not authorize actions.

Start with questions the records can answer. How many agreed capabilities reached acceptance, with what elapsed time, cost and rework? Where did work wait? How often did conflicts or changed assumptions require another attempt? What did each check, including design review, find that mattered? Drop checks that do not find significant issues (D96). If removal would change an agreed requirement, seek user approval first. Compare arrival and landing rates, queue age, check duration, pool waits, disk use and failed attempts before changing grouping or capacity. Avoid using ticket counts as a proxy for delivered value. Metrics, sampling, retention of bulky artifacts, simulation and forecasting methods remain open.

`gui2 summary WORKSPACE` gives out the figures for them, for one project, as one JSON object without prose. An agent that is asked for a summary reads it and writes one. The command collects and stores nothing, adds nothing up, and gives no score, estimate or price. Each owner reads its own facts:

| Fact | Owner |
|---|---|
| What was accepted and when, the steps and attempts, waits, decisions, findings, and which conversation did what | Work, `History`, asked of a snapshot |
| The tokens of a conversation | Sessions, `ReadUsage`, from Freehand's journal |
| Each try to get a commit to main, also a refused one, with its outcome and the seconds of each check that ran | Work, `History`, from the table `merges`. What the merge queue and `dev check` of earlier builds recorded is not read |

- *Missing is not zero.* A time or number that is not known is left out or has the reason beside it (`Missing`), never 0 or a made-up date. A time is also left out if it has not come yet. Freehand writes 0 input tokens if the service reported no usage: `Unmeasured` counts those answers, and `Unreadable` the lines of the journal that cannot be read. With either, the tokens are only a minimum.
- *Once.* A compaction is a call. A refresh of the cache is none, but its tokens count. A ticket for two stages is one ticket.
- *Tokens belong to conversations.* `Input` includes `Cached`. An implementer's covers all attempts, a reviewer's its rechecks. Those of the manager, coordinator, architect and planner are not divided among stages. The manager's include its work before production. Conversations that GUI 2 did not start are not in it.
- *Not stored:* pauses, why an order waited in the past, when work on a new version began that nobody had asked for, and the tokens of answers that broke off.

### Architecture checks when software exists

Use Go visibility and `internal` boundaries. Go rejects import cycles. Compare project package edges from `go list -deps -json` with the component map and check that clients use published operations. An `internal` directory alone does not enforce sibling dependencies. Review effects that syntax cannot prove: one owner for each decision, caller effort, concentration of edits, test and instruction copies, and independent file organization. Start with the applicable build, `go vet` and, for changed typed Python, type checking. Do not add a separate architecture reviewer or policy engine by default.

These are candidate checks, not a permanent test inventory. Before writing a permanent test, name the requirement, behavior, consequence of failure and existing coverage gap (D9). Use the cheapest check through a stable interface that detects the error. Keep small and medium checks in the fast run for submitted and combined code as applicable. Use the size limits and a separate scheduled run for live or heavy work. A live acceptance check is still needed before relying on the behavior. Preserve evidence of version, inputs and limitations.

| Boundary and failure that matters | Cheapest useful observation | Further acceptance where needed |
|---|---|---|
| P, S: wrong project, stale steering or repeated manager text | Medium: isolated Freehand, a pseudo-terminal, two sessions and a scripted local model. Check the full pair on resume, both compaction paths, fresh wake and retry. Check stale writes as soon as the manager or coordinator can save. Test two user saves during a command when live updates are supported. | Large: start a visible terminal from Claude Code, establish and resume a real project on the selected model. Check the effective context limit. |
| M, R: dropped message, false sign-out or lost worker | Medium: separate processes, a busy recipient, missing result and a wait across restart. Try a reply before and after the wait, including during pause. Verify origin, target and one permitted resumption. | Large: real independent Freehand delegates, sign-out and recall, including a direct manager follow-up. |
| W, A: stale release, duplicate start or incorrect capacity | Small: change one review revision or dependency and compare eligible work. Medium: race two claims for the same ticket or final slot, interrupt after assignment and submission, restart and inspect starts and receipts. | Exercise parallel tickets from different stages, a blocked ticket, a correction with no ordinary slot and a project pause. |
| D, L: an unchecked version on main, a lost or doubled change, wrong worktree | Medium: a failing check, a check that does not name its file and a push leave main where it was. A merge is killed at each step, and the change is on main once. One order goes through the built commands to main and to the start of the next. | Large: a complete build with scripted agents (`trials/`), killed at three moments of a merge. |
| F: premature acceptance or repeated corrections | Small: missing stage evidence, completed ticket alone, accepted stage, linked fix and new observation. Inspect review jobs. | Exercise the delivered behavior on the integrated revision and compare review outputs to the original requirement. |

`trials/` tries a complete build from outside, through its commands. `kit.py` makes the home, project and repository, plays the manager, and is the model that the scripted `claude` of the Freehand tests asks: one function per role gives the agent's next command. A scenario waits for events in the records and on main, never for a time. What belongs to a trial is recognised by its folder: a process that works there or whose program lies there, and everything such a process began. Only that is ended, and only that folder is deleted. `crash.py` stops a merge from outside, in the project's own check and in a `reference-transaction` hook of the trial's repository, and kills everything there; a process is stopped before any is killed, so that none reacts to the end of another. `old_way.py` has what only the merge queue and the pool of an earlier build need, and goes after the change-over. No scenario is a check before a merge.

Use consistent code conventions for fresh implementers. Follow [How we build here](principles.md). Review the diff for repeated validation and extra abstractions. Disclose local simplification and compare behavior before and after. Qualify larger refactoring by the actual difficulty, who faces it, improvement and cost. Keep broader work separate. The later comparison of lightweight implementer guidance with almost none remains an experiment (D47).
