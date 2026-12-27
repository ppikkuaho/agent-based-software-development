# When Claude's plan is used up

**Is it?** Claude's words, if its plan refused an agent in the last three minutes:

    find ~/.local/share/gui2/core/agents -maxdepth 1 -name plan-used-up -mmin -3 -exec cat {} +

Nothing: it is not, or nobody asks Claude.

**Go on with Astra**, in `~/Documents/gui2-app`, only with these three roles, which were judged good (27 December 2026):

    sh core/to-astra.sh builder reviewer tester

Their new agents begin with Astra. One line says whether it is done, or why not.

**Make room:** builders that wait for Claude keep their places. `core projects` shows how many places there are: note the number. `core list` shows the builders at work as `with builder-` and a number, without `after`. Before the switch, all of them wait for Claude. Raise the number by as many, not more, because too many beginnings at once are refused:

    core builders N

**What still waits:** the manager, coordinator, planner, QA lead and both architects. So new orders, findings and new versions wait too. What Claude had begun goes on by itself later.

**No work in another project until you are back:** only GUI 2's own data may go to Astra, and the command looks at the other projects only when it is called.

**Back**, once the first command shows nothing. Too early does no harm: agents wait, and the words are there again.

    sh core/to-astra.sh back

Then set `core builders` to the number from before. Agents that began with Astra usually finish their work with it.
