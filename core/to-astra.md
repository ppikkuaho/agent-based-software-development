# When Claude's plan is used up

**Is it?** This shows the last word of each agent that waits for it. It is, as long as the time named there lies ahead:

    find ~/.local/share/gui2/core/machines/output -type f -mtime -8 | xargs -n 99 tail -qn 1 | grep -E "hit your .*limit|^The plan is used up until"

**Go on with Astra**, in `~/Documents/gui2-app`, only with these three roles, which were judged good (27 December 2026):

    sh core/to-astra.sh builder reviewer tester

Their new agents begin with Astra. One line says whether it is done, or why not.

**Make room:** builders that wait for Claude keep their places. `core projects` shows how many places there are: note the number. `core list` shows the builders at work as `with builder-` and a number, without `after`. Before the switch, all of them wait for Claude. Raise the number by as many, not more, because too many beginnings at once are refused:

    core builders N

**What still waits:** the manager, coordinator, planner, QA lead and both architects. So new orders, findings and new versions wait too. What Claude had begun goes on by itself later.

**No work in another project until you are back:** only GUI 2's own data may go to Astra, and the command looks at the other projects only when it is called.

**Back**, as soon as that time has come:

    sh core/to-astra.sh back

Then set `core builders` to the number from before. Agents that began with Astra finish their work with it.
