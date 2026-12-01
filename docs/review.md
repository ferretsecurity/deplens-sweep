# Review dependency coverage

Enable a coverage review when you want to check what DepLens may have missed.
Codex reads the checkout and saved inventory in a read-only sandbox. It looks
for conventional declarations such as `requirements.txt` and project-specific
ones such as a script that downloads a build tool. The report cites a repository
path and line for each finding and explains what Codex inspected.

## Run a review

1. Install `deplens` and `codex` on your PATH and sign in with `codex login`.
   The reviewer uses named filesystem permissions and structured output, tested
   with Codex CLI 0.169.0 on Linux. It uses `gpt-6.1-terra` at medium reasoning.
2. Add `review: true` at the top level of your sweep YAML. Review is off by
   default. Every connection in a review run must use GitHub. Sweep checks each
   repository's current visibility and GitHub-detected license before cloning or
   reusing an inventory. Private repositories and repositories with missing,
   unknown, or non-OSI-approved licenses fail the eligibility check. Sweep uses
   a pinned list of OSI-approved license IDs.
3. Run `./deplens-sweep --config sweep.yaml`. For a github.com review connection
   with `token_env: GITHUB_TOKEN`, sweep can use your existing
   `gh auth login --hostname github.com` session if the variable is unset.

For a larger run, the [open-source example](../sweep-oss.yaml) selects 1,000
GitHub projects by star count and requests a review of every one. Copy the file
and shorten `include.repositories` to choose a smaller batch. To refresh the
full list from GitHub, run `python3 scripts/generate-oss-corpus.py`.

## Read the report

Open the batch summary and follow each repository's `review.report` path
relative to the results directory. Sweep saves `review.md` beside `scan.json`.
The report identifies missed dependency sources, missed references, and
limitations DepLens already reported. Finding a gap counts as a successful review.

The summary records inventory and review outcomes separately. A scan with
partial or failed source extraction can receive a completed review. Its
inventory outcome stays failed, so a later run retries the scan. Acquisition
errors and invalid scan output skip review. A failed review makes the batch
incomplete and keeps the inventory available. Run the same command again to
reuse matching complete inventories and reports and retry unfinished work.
