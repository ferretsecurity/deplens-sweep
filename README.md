# deplens-sweep

Run DepLens across selected GitHub and GitLab repositories and save a JSON
dependency inventory for each one. Repeat the sweep to scan changed default
branches and reuse complete inventories when the commit, scanner, and scan
settings still match.

## Quickstart

On Linux, install Go 1.25.6 or newer, Git, a POSIX shell, and the `deplens`
executable on your PATH. From the root of this repository, build the CLI:

```sh
go build -o deplens-sweep ./cmd/deplens-sweep
```

Save this as `sweep.yaml` to scan one GitHub repository:

```yaml
results_dir: ./results
connections:
  - name: github
    provider: github
    server_url: https://github.com
    token_env: GITHUB_TOKEN
    include:
      repositories: [go-chi/render]
```

Set `GITHUB_TOKEN` to a token with API and repository read access. If you're
signed in with the GitHub CLI, you can use `export GITHUB_TOKEN="$(gh auth token --hostname github.com)"`.
Then run:

```sh
./deplens-sweep --config sweep.yaml
```

## Find your results

Open `results/batches/<batch-id>.json`. The CLI also prints this summary to
stdout and progress to stderr. Find the repository in the `repositories` array
and open `results/<result>/scan.json`, using that entry's `result` value.

A `complete` outcome means the sweep saved a new inventory. Run the same command
again with unchanged inputs and a `reused` outcome points to the original scan.

## Optional coverage review

Set `review: true` to have Codex check eligible public GitHub repositories
for dependencies DepLens may have missed. Follow `review.report` in the batch
summary to read the findings in `review.md`. See the [coverage review guide](docs/review.md)
for setup, license requirements, and the 1,000-repository example.

## Documentation

- Select repositories on [GitHub](docs/github.md) or [GitLab](docs/gitlab.md).
- [Configure connections and scanner settings](docs/connections.md).
- [Read batch outcomes and understand reuse](docs/reuse.md).
- Plan a larger sweep with [worker limits and timeouts](docs/execution.md), [disk space settings](docs/disk.md), and [retry behavior](docs/retries.md).
- [Recover an interrupted run](docs/recovery.md).
- [Run the tests](docs/verification.md).
