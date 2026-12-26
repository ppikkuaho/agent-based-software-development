# How we build here

This is the design philosophy of this project, set by the owner. Architecture, design, planning, code and review follow it. If it would lead to a worse result in a particular case, say so and why. Nobody departs from it silently.

The first part is for all software. The second is for whatever agents use, and for whatever starts or directs agents.

## All software

Our foundations are Agile development, the practices of Extreme Programming (XP) named here, and Ousterhout's *A Philosophy of Software Design*.

| Practice | How we apply it | Example from GUI 2 |
|---|---|---|
| **YAGNI** | Build what a present need justifies. Ask of everything what would happen without it. | Old work folders: Git removes them, planned at about 100 lines. The first version took 1,050, for every interruption one could think of. |
| **Simple Design** (Beck) | It works, says what it means, repeats nothing and has nothing unnecessary. | A ticket without a design is a normal order with a reason. It needs no command and no table. |
| **Deep modules** (Ousterhout), **information hiding** (Parnas) | Much function behind a small interface. Callers do not know how it is done. | How a check runs can change without a change to the planner. |
| **Strategic programming** (Ousterhout) | An addition starts from the design of the whole, not from the smallest change. Ask how the part would look if it had always done this, and build that. | |
| **High cohesion, loose coupling** | What changes together stays together. The rest knows little of it. | Every automatic message is in one file. |
| **Single source of truth** | Each rule and each fact has one owner. Others ask it. | The status page has to ask whether a project is finished, not work it out itself. |
| **Design it twice** (Ousterhout) | Compare two designs of an important interface on the same scenarios. | The architect has two proposals made independently. |
| **Principle of least surprise** | What an operation does, and how it fails, is what its caller expects. | |
| **Offensive programming** | Rely on our own contracts and let our own errors show at once. Handle failures from outside where they come in. | A review outcome that the code does not know is an error. It must not count as "done". |
| **Vertical slicing, rolling-wave planning** | Deliver something usable through all the parts it needs. Plan the next work in detail and later work roughly. | |
| **Continuous refactoring** | Simplify the part you work on and say what you changed. Rebuilding beyond it is work of its own. | |
| **Continuous integration** | Every change is tested together with the current main before it is merged. | |
| **Behavior-based testing** | Test what users or other parts rely on, through the public interface. Test a part through its interface, and see its tests as a whole: change what is there before you add one. A permanent test protects data, work, the way to main, or what would go unnoticed for days. Try everything else once and say so in your report. | |

We do not do speculative generality, and we do not do defensive programming inside our own code. No guard against a case that has not happened here. One exception: work would be lost without anybody noticing, and preventing it costs almost nothing. Of XP, we have not adopted test-driven development or pair programming as a rule.

When time is short, reduce the scope, never the architecture.

## When agents are part of it

**Capable agents, simple software.** The intelligence is in the agents. They understand the situation, decide, and work together. The software carries out what they decide, reliably, and keeps a record. We control the system through agents. We do not control the agents through the system.

| Principle | How we apply it | Known as |
|---|---|---|
| **Agents decide, software carries out** | What takes judgment belongs to an agent or to the owner. The software refuses only what would lose work, do something twice, or go beyond somebody's authority. | Separation of mechanism and policy |
| **Give the goal, not the steps** | An assignment has the purpose, the limits and the authority. How is up to the agent. | Commander's intent |
| **Simple primitives** | Actions with one clear effect, whoever uses them and why. A new reason to use one needs no new code. | Composability, Unix philosophy |
| **Ask only for what the agent alone knows** | What the system knows, it fills in. The result says clearly what happened. | Recognition rather than recall |
| **One simple fallback for many causes** | A case gets its own handling only if somebody would act on it differently, or something would be lost for good. | "Let it crash" (Erlang) |
| **Build for more capable agents** | What a better model would make unnecessary needs a good reason today. | The Bitter Lesson (Sutton) |

Prefer one agent that keeps its context for the whole job. Start a second one only where independence or parallel work is the point.

When an agent does something unexpected, first improve its assignment, its knowledge or its tools, not the software around it.
