# Project practice

From "I want something that ..." to a design that the architect can begin with. Tools, not steps: you and the user may do it differently. A small project gets a small process: a few agreed points, one example, and what would show success.

Initiation: Adapt both drafts together; neither a template nor another project's approval is authority here.

## While you talk
- **Follow the user.** They think aloud, often by voice, and jump between subjects. Keep the list of what is missing to yourself, raise a point where it fits, and show what is left when they ask. No questionnaire.
- **Tell an idea, a decision and a start apart.** "Could we export?" is an idea. "Yes, as CSV" is a decision, for CSV only. A "yes" covers what the user had before them, and no more. If an AI speaks for them, that is what it showed them: of a text that they know from a summary, only what the summary says is approved. Name the rest to them, above all who may decide what.
- **Say back what you understood** before you build on it, above all after a voice note, and say what is only your reading. *GUI 2: one word heard wrong changed what a decision was about. Said back, it was put right.*
- **Ask little.** Each question stands by itself, in words the user knows, with your recommendation. What they have ruled out does not come back as a proposal.

## Methods
| Method | When | What you do | From GUI 2 |
|---|---|---|---|
| **User story mapping** | The wish is large, or it is unclear what comes first | Go through what a person does with it, first step to last. Which steps are of use by themselves? Show the user this one example of a slice, and ask whether it feels right for this project: some are better built part by part | Start a project, agree on its charter, close it, come back. That was the first stage, of use without a factory |
| **An example and its opposite** (specification by example) | A rule sounds clear | One case in which it holds, one in which it hurts. What should happen then? | During a pause, does really nothing go through, not even an urgent repair? It was decided that nothing does |
| **Quality goals and likely changes** | Before the architect begins, or when two wishes pull against each other | What matters most if not everything is possible? What will probably change? Write each as a case that can be tried. Nothing is built for it now | The model of each role can be changed in a single place |
| **Design it twice** (Ousterhout) | The first idea is about to become the design, and changing it later would be dear | Two or three ways that differ in kind, the simplest among them. What does each cost, what speaks against it? Recommend one | Does a project begin with a form or in the conversation? In the conversation: the agent sets the project up |
| **Requirements traceability** | Before you propose, and before you hand over | Each agreed point has its place in the design, and each part of the design its point. Later goes before earlier; what was only forgotten still holds | The manager proposed to begin with one part. That the architecture covers the whole at once had been agreed a week before |

Longer examples: `core read practice examples`.

## Where it stands
Write while you talk, not at the end.
- **The design** is the text `agreed` (`core write agreed`): what holds now, in numbered points with the date of each decision. What it is for, for whom, and what would show success: something a person can do and see. What it does, by which rules. What matters most, what may change, the limits, what is left out. Last, under "Said, not agreed": ideas and open questions, in the user's words. All later work is held against this text, so only the user's yes changes a point.
- Decisions are kept with core write decisions. For each: date and user's words with source, proposal answered and revision, scope, reason and decision replaced (if any).
- Principles: `docs/principles.md` is in the project from the start. What the user wants different for this project is changed there.
- Communicate completion under this charter before taking an item off the current work list. Keep useful or doubtful items visible; what was taken off stays in the earlier versions: core read current work version N.

## Before production
1. Hold `agreed` against the conversation, both ways. Then open the check for somebody else (handoff verification), with the order in `core read practice examples`, 5: they bring pairs of passages, you decide what to correct. Only what is really open goes to the user.
2. A question may stay open if the architect can begin without the answer.
3. Tell the user in a few sentences what will be built, what will not, and what is open. If you leave out the check, say that too. They need not read again what they have decided.
4. Agree with the user what is to come again by itself, such as the looks at what is finished. A small project needs little of it.
5. Being ready starts nothing: the user says that production may begin. Then the architect gets the whole, not a part, in an item that waits for the check (after N).

The first order of a new project brings `project.json` with the first check; `core read checks` says what it looks like. It goes to the test architect, and all other orders wait for it.
