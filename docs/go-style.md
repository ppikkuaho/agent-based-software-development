# Go style

For whoever builds or reviews Go here. Answer each question with yes, or say in the report why not. This guide comes before the code around it: do not copy old code that breaks a rule, and mend it where you change it anyway.

A reviewer opens one finding for all breaches of a change, each with its number and what it costs whoever changes this next. What costs nothing is left out.

**The whole**

1. Does the change do things the way its part already does them? Search before you write a helper. A better way for the whole part is work of its own.

**Files and packages**

2. Does each file own one decision, such as a format or a rule, that can change without an edit in another file? That things happen one after the other is no reason for a file.
3. Does another package use everything that is public? Does it say once, at the door of the part, what a caller gets, also if nothing is found, and nothing about how?

**Functions**

4. Does it add something? Only a door may just pass its parameters on.
5. Can its job be said in one sentence without "and"? Take a piece out only if it makes sense alone. One that needs most of the variables around it does not.
6. Does it have at most three results, with the error? More are a struct with named fields. Does no true or false choose between two jobs? Not `End(e, true)`, but `Reassign(e)` and `Withdraw(e)`.
7. Does the name say what comes back or what is done, and does the same word mean the same in every part? An error is called `err`.

**Errors**

8. Is each error dealt with right below its call, so that the normal path is not indented, and either returned or reported, not both? Does it name the thing and what is wrong with it? Not `errors.New("bad number")`, but `fmt.Errorf("%d waits for %d", n, item)`. Where work goes on after one, does a comment say why?

**Comments**

9. Does it say why, or what the code cannot show, and can it be understood alone? Not "the day shows a slip", but "The answer names the day, so that whoever typed a wrong one sees it."
