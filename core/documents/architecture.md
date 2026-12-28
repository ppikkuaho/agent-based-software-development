# Documents

## What it is for
Documents keeps every text of a project in all its versions: the charter, the list of current work, the roles' instructions, the text of each order and finding. Nobody overwrites words that he has not read.

It hides where a text lies: in the records, in a file of the user's, or in the program itself, which brings the texts that a project begins with. What it promises the other parts stands in the comments of its `Door`, in `documents.go`.

## What is fixed
The regular look is “review: one part”; `core whenever` gives the interval.

| Fixed | Who checks it |
|---|---|
| A text is found only by its project and its name. So a name stays for good, and so does the way `key` in `internal/texts` puts the two together. Otherwise the texts written so far are still in the records, but nobody finds them. | `core/trial.py` with the version in use |
| Other parts ask by name for texts that come with the program, as `new project` or `role designer`. Whoever renames one looks for the name in all of `core`, also in the texts. | The regular look |
| The roles planner and design-planner belong together: a change in one goes into the other. | The regular look |
| The charter and the current work are read inside an act, while everybody else waits, and at least once a second. So they stay few and small, and the project's folder is on this Mac's own disk. | The regular look |

## Why it is so
- **For the charter and the current work the file is the text, and the records are its earlier versions.** The other way round, the file would be a copy, and what the user changes in it with their own editor would not count.
- **A write by somebody who has not read the newest version is refused, not merged.** The writer then has both texts, and understands them better than a program does.
- **The texts that come with the program are not copied into each project.** So a better one goes through review and main like code, and reaches every project with the next version. The price: a project's own text gets no changes as long as it says something else.
- **An own text counts only until it is the same as the program's.** Otherwise it would hide the next change, and nobody would see that. So writing the program's words goes back to the program's text, and there is no command for it. It is noticed only when somebody asks for the text meanwhile: for "every role" and the roles of the lasting agents each second, for others perhaps not for days. When somebody goes back to the version whose text the own one was written over, the own one counts again; after a way back to any third text, the program's.

## What was left out
| Left out | Time for it |
|---|---|
| An index for `core find`, which now reads the newest version of every text; 12 MB took 0.05 seconds in a trial | When it takes 0.3 seconds in use |
| Refusing an agent that writes a role's text; the version has its name | When one has done so without the user's yes |
| `core read NAME version 0`, the text as it comes with the program, once a project has written its own | When somebody has to compare the two |
