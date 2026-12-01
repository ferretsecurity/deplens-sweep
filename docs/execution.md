# Workers and deadlines

Set batch execution limits at the top level of the YAML configuration:

```yaml
workers: 3
timeout: 60m
```

Both settings are optional. `workers` defaults to 3 and must be a positive
integer. `timeout` defaults to 60 minutes and must be a positive Go duration,
for example `30m`, `90s`, or `1h`.

The worker limit bounds active repository attempts within one invocation. It
works with one connection and exact repository selections. Each active attempt
has its own temporary checkout. A worker saves its repository outcome and
removes that checkout before taking another repository. The coordinator writes
batch summaries as outcomes arrive, so concurrent scans do not write the same
summary at once. During the batch it rewrites the summary when an outcome
arrives at least 10 seconds after the previous save, and it always saves before
the command exits. Attempts and latest references are saved as each repository
finishes, so a forced kill can lose summary entries recorded since the last
save, not results.

For GitLab connections, attempts start while discovery of the same connection
continues; GitHub discovery finishes before its attempts start. Discovery
failures are added to the summary after that connection's attempts finish.
Until then, saved summaries report `discovery_complete: false`, so a forced kill
during that window leaves a summary that does not claim complete discovery.

The timeout is one total budget for Git acquisition, checkout verification,
deplens analysis, and the optional Codex review. A review-only retry gets a new
timeout for its checkout and review. Discovery happens before the repository
budget starts. A slow
clone uses time that the scanner would otherwise have. On timeout, the command
kills the affected process group, including its child processes, saves a failed
outcome, removes the checkout, and continues other selected repositories. Any
failed attempt makes the batch exit status nonzero. SIGINT and SIGTERM cancel
active work and mark repositories that have not started as unprocessed.

Process group cleanup also runs after a command exits, so background children
cannot keep working after their attempt finishes. Children must remain in the
command's process group. External commands that deliberately detach into a new
process group are outside this cleanup guarantee. SIGKILL of deplens-sweep
bypasses normal cleanup.

A shallow clone reduces Git history. It can still have a large working tree.
Increasing `workers` increases the number of simultaneous working trees and the
scanner processes consuming memory and CPU. Choose the worker count for the
available machine capacity.

Sweep resolves and verifies the default-branch commit even if the branch moves
during cloning. Clones skip submodules and Git LFS content. Select a submodule's
repository separately to scan it.

For recurring runs, invoke the CLI through your scheduler. Progress goes to
stderr, including finished, active, and queued counts every 30 seconds during
longer runs. Redirect stdout to save the final JSON summary.
