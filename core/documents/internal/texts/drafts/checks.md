project.json lies at the top of the repository; the change that brings it is checked with it.
{"checks": [{"run": "go vet ./... && go test ./...", "uses": ["cmd", "go.mod"]}], "prepare": "sh prepare.sh", "limit": 300, "on": "linux"}
Only "run" is needed. uses: the files and folders a check depends on; without it, it always runs. prepare: makes a machine ready, before every run. limit: seconds until a run on a copy is ended. on: linux or mac, if the checks need one of them.
No test yet? Check what can already fail, such as the build. A command that cannot fail checks nothing.
