# Run the tests

From the repository root, run:

```sh
go test ./...
go vet ./...
```

The tests invoke the CLI against local provider fixtures and temporary Git
repositories. They check exit status, saved JSON, authentication, revision
accuracy, and cleanup, including under process failures and disk pressure.

To include the real-scanner integration, point the suite at a DepLens binary:

```sh
SWEEP_REAL_DEPLENS=/absolute/path/to/deplens go test ./...
```

This opt-in test scans a known requirements file and checks the saved inventory.
For a manual run against both hosting providers, see the [test run guide](test-run.md).
